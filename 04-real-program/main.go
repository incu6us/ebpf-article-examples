//go:build linux

// Command tcpwait prints how long a process waits for an answer on each TCP
// connection. It loads the eBPF program from bpf/tcpwait.c into the kernel
// and reads the events that the program sends back.
//
//	tcpwait -pid 1234
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
	"github.com/cilium/ebpf/rlimit"
)

//go:generate sh -c "bpftool btf dump file /sys/kernel/btf/vmlinux format c > bpf/vmlinux.h"
//go:generate go tool bpf2go -target $GOARCH -type event tcpwait bpf/tcpwait.c
//go:generate go tool bpf2go -target $GOARCH broken bpf/broken.c

// tracer is the loaded program with its probes attached.
type tracer struct {
	objs   tcpwaitObjects
	links  []link.Link
	events *ringbuf.Reader
}

// start loads the program for one process and attaches it to the kernel.
// ringSize is the size of the ring buffer in bytes, 0 keeps the size from the C file.
func start(pid, ringSize uint32) (*tracer, error) {
	// Kernels before 5.11 count eBPF memory against the locked memory limit.
	if err := rlimit.RemoveMemlock(); err != nil {
		return nil, err
	}
	spec, err := loadTcpwait()
	if err != nil {
		return nil, err
	}
	if err := spec.Variables["target_pid"].Set(pid); err != nil {
		return nil, err
	}
	if ringSize != 0 {
		spec.Maps["events"].MaxEntries = ringSize
	}

	t := &tracer{}
	// The verifier runs here. If it refuses the program, err carries its log.
	if err := spec.LoadAndAssign(&t.objs, nil); err != nil {
		return nil, err
	}
	for _, p := range []struct {
		symbol string
		prog   *ebpf.Program
		ret    bool
	}{
		{"tcp_sendmsg", t.objs.OnSend, false},
		{"tcp_close", t.objs.OnClose, false},
		{"tcp_recvmsg", t.objs.OnRecv, false},
		{"tcp_recvmsg", t.objs.OnRecvDone, true},
	} {
		attach := link.Kprobe
		if p.ret {
			attach = link.Kretprobe
		}
		l, err := attach(p.symbol, p.prog, nil)
		if err != nil {
			t.close()
			return nil, err
		}
		t.links = append(t.links, l)
	}
	if t.events, err = ringbuf.NewReader(t.objs.Events); err != nil {
		t.close()
		return nil, err
	}
	return t, nil
}

// next waits for the next event from the kernel.
func (t *tracer) next() (tcpwaitEvent, error) {
	var e tcpwaitEvent
	rec, err := t.events.Read()
	if err != nil {
		return e, err
	}
	err = binary.Read(bytes.NewReader(rec.RawSample), binary.NativeEndian, &e)
	return e, err
}

// dropped returns how many events found no room in the ring buffer.
func (t *tracer) dropped() (uint64, error) {
	var n uint64
	err := t.objs.Dropped.Get(&n)
	return n, err
}

// close detaches the probes and removes the program from the kernel.
func (t *tracer) close() {
	if t.events != nil {
		t.events.Close()
	}
	for _, l := range t.links {
		l.Close()
	}
	t.objs.Close()
}

func main() {
	pid := flag.Uint("pid", 0, "process to watch")
	flag.Parse()
	if *pid == 0 {
		flag.Usage()
		os.Exit(2)
	}

	t, err := start(uint32(*pid), 0)
	if err != nil {
		var ve *ebpf.VerifierError
		if errors.As(err, &ve) {
			log.Fatalf("the verifier refused the program:\n%+v", ve)
		}
		log.Fatal(err)
	}
	defer t.close()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		t.events.Close() // makes next return ringbuf.ErrClosed
	}()

	fmt.Printf("watching pid %d, Ctrl-C to stop\n", *pid)
	for {
		e, err := t.next()
		if errors.Is(err, ringbuf.ErrClosed) {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("remote port %d: waited %d ms\n", e.Port, e.WaitNs/1_000_000)
	}
	n, err := t.dropped()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("dropped events: %d\n", n)
}
