// Does not even compile. It has 600 bytes of local variables and a program gets
// 512 bytes of stack. clang stops with "Looks like the BPF stack limit is exceeded".
// check.sh compiles it and checks the message. It is not part of go generate.
#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>

char LICENSE[] SEC("license") = "GPL";

SEC("kprobe/tcp_recvmsg")
int BPF_KPROBE(big_stack, struct sock *sk)
{
	char buf[600] = {};
	bpf_probe_read_kernel(buf, sizeof(buf), sk);
	bpf_printk("first byte %d", buf[0]);
	return 0;
}
