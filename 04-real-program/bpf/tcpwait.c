// tcpwait: how long does a process wait for an answer on each TCP connection?
// The kernel side. It measures the time from a send on a socket to the next
// data received on it and sends one event per answer to user space.
#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>
#include <bpf/bpf_core_read.h>
#include <bpf/bpf_endian.h>

char LICENSE[] SEC("license") = "GPL";

// The process to watch. The loader sets it before the program is loaded.
const volatile __u32 target_pid;

// Events that found no room in the ring buffer. The loader reads it at the end.
__u64 dropped;

struct event {
	__u64 wait_ns;
	__u16 port;
};
// Keeps the type in the object file, so bpf2go can make a Go struct from it.
const struct event *unused __attribute__((unused));

// When did the process last send on a socket? Key: the address of the socket.
struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 10240);
	__type(key, __u64);
	__type(value, __u64);
} sent SEC(".maps");

// Which socket is a thread reading from right now? Key: the thread id.
struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 10240);
	__type(key, __u32);
	__type(value, __u64);
} reading SEC(".maps");

// The way to user space.
struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 256 * 1024);
} events SEC(".maps");

SEC("kprobe/tcp_sendmsg")
int BPF_KPROBE(on_send, struct sock *sk)
{
	if (bpf_get_current_pid_tgid() >> 32 != target_pid)
		return 0;

	__u64 key = (__u64)sk;
	__u64 now = bpf_ktime_get_ns();
	bpf_map_update_elem(&sent, &key, &now, BPF_ANY);
	return 0;
}

// A closed socket gives its address back and the kernel hands it to a later
// socket. Without this probe the new socket would inherit the old send time.
SEC("kprobe/tcp_close")
int BPF_KPROBE(on_close, struct sock *sk)
{
	__u64 key = (__u64)sk;
	bpf_map_delete_elem(&sent, &key);
	return 0;
}

SEC("kprobe/tcp_recvmsg")
int BPF_KPROBE(on_recv, struct sock *sk)
{
	__u64 id = bpf_get_current_pid_tgid();
	if (id >> 32 != target_pid)
		return 0;

	__u32 tid = id;
	__u64 key = (__u64)sk;
	bpf_map_update_elem(&reading, &tid, &key, BPF_ANY);
	return 0;
}

SEC("kretprobe/tcp_recvmsg")
int BPF_KRETPROBE(on_recv_done, int ret)
{
	__u32 tid = bpf_get_current_pid_tgid();
	__u64 *skp = bpf_map_lookup_elem(&reading, &tid);
	if (!skp)
		return 0;
	__u64 key = *skp;
	bpf_map_delete_elem(&reading, &tid);
	if (ret <= 0)
		return 0;

	__u64 *sent_at = bpf_map_lookup_elem(&sent, &key);
	if (!sent_at)
		return 0;
	__u64 wait_ns = bpf_ktime_get_ns() - *sent_at;
	bpf_map_delete_elem(&sent, &key);

	struct event *e = bpf_ringbuf_reserve(&events, sizeof(*e), 0);
	if (!e) {
		__sync_fetch_and_add(&dropped, 1);
		return 0;
	}
	struct sock *sk = (struct sock *)key;
	e->wait_ns = wait_ns;
	e->port = bpf_ntohs(BPF_CORE_READ(sk, __sk_common.skc_dport));
	bpf_ringbuf_submit(e, 0);
	return 0;
}
