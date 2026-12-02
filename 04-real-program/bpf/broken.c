// Programs that the verifier refuses to load. Each one has one mistake.
// verifier_test.go loads them one by one and checks the error message.
#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>

char LICENSE[] SEC("license") = "GPL";

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 10240);
	__type(key, __u64);
	__type(value, __u64);
} sent SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 256 * 1024);
} events SEC(".maps");

// Mistake: the lookup can find nothing and return NULL. The program uses the result anyway.
SEC("kprobe/tcp_recvmsg")
int BPF_KPROBE(no_null_check, struct sock *sk)
{
	__u64 key = (__u64)sk;
	__u64 *sent_at = bpf_map_lookup_elem(&sent, &key);
	__u64 wait_ns = bpf_ktime_get_ns() - *sent_at;
	bpf_printk("waited %llu ns", wait_ns);
	return 0;
}

// Mistake: sk is an address inside the kernel. The program reads through it directly
// and does not use BPF_CORE_READ.
SEC("kprobe/tcp_recvmsg")
int BPF_KPROBE(direct_read, struct sock *sk)
{
	__u16 port = sk->__sk_common.skc_dport;
	bpf_printk("port %d", port);
	return 0;
}

// Mistake: the program reserves room in the ring buffer. On one path it returns
// and neither submits nor discards it.
SEC("kprobe/tcp_recvmsg")
int BPF_KPROBE(lost_reservation, struct sock *sk)
{
	__u64 *e = bpf_ringbuf_reserve(&events, sizeof(*e), 0);
	if (!e)
		return 0;
	if (bpf_get_current_pid_tgid() >> 32 == 1)
		return 0;
	*e = bpf_ktime_get_ns();
	bpf_ringbuf_submit(e, 0);
	return 0;
}

// Mistake: a loop that has no end.
SEC("kprobe/tcp_recvmsg")
int BPF_KPROBE(endless_loop, struct sock *sk)
{
	__u64 key = (__u64)sk;
	for (;;) {
		if (bpf_map_lookup_elem(&sent, &key))
			break;
		key++;
	}
	return 0;
}
