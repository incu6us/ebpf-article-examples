//go:build linux

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cilium/ebpf"
)

// pingPong starts a server on the loopback interface that answers every
// message after delay and returns a connection to it.
func pingPong(t *testing.T, delay time.Duration) (net.Conn, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4)
		for {
			if _, err := c.Read(buf); err != nil {
				return
			}
			time.Sleep(delay)
			c.Write([]byte("pong"))
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, ln.Addr().(*net.TCPAddr).Port
}

func exchange(t *testing.T, c net.Conn) {
	t.Helper()
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
}

// The test process watches itself: one call to a server that takes 50 ms.
func TestWaitIsMeasured(t *testing.T) {
	c, port := pingPong(t, 50*time.Millisecond)
	tr, err := start(uint32(os.Getpid()), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()

	exchange(t, c)

	tr.events.SetDeadline(time.Now().Add(2 * time.Second))
	e, err := tr.next()
	if err != nil {
		t.Fatal(err)
	}
	wait := time.Duration(e.WaitNs)
	if int(e.Port) != port || wait < 50*time.Millisecond || wait > 500*time.Millisecond {
		t.Fatalf("got port %d wait %v, want port %d and a wait of about 50 ms", e.Port, wait, port)
	}
}

// Nobody reads a ring buffer of one memory page. It fills up and the program
// counts the events that it had to drop.
func TestFullRingBufferDropsEvents(t *testing.T) {
	c, _ := pingPong(t, 0)
	tr, err := start(uint32(os.Getpid()), uint32(os.Getpagesize()))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()

	const calls = 400
	for range calls {
		exchange(t, c)
	}

	dropped, err := tr.dropped()
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	tr.events.SetDeadline(time.Now().Add(200 * time.Millisecond))
	for {
		if _, err := tr.next(); err != nil {
			break
		}
		kept++
	}
	t.Logf("%d calls, page size %d: %d events kept, %d dropped", calls, os.Getpagesize(), kept, dropped)
	if dropped == 0 || kept == 0 {
		t.Fatalf("kept %d, dropped %d, want both above zero", kept, dropped)
	}
}

// Every program in bpf/broken.c has one mistake and the verifier names it.
// With SAVE=1 the full verifier logs go to images/src/.
func TestVerifierRefusesBrokenPrograms(t *testing.T) {
	for name, want := range map[string]string{
		"no_null_check":    "invalid mem access 'map_value_or_null'",
		"direct_read":      "invalid mem access 'scalar'",
		"lost_reservation": "Unreleased reference",
		"endless_loop":     "infinite loop detected",
	} {
		t.Run(name, func(t *testing.T) {
			spec, err := loadBroken()
			if err != nil {
				t.Fatal(err)
			}
			// Load this program alone, so the error belongs to it.
			for other := range spec.Programs {
				if other != name {
					delete(spec.Programs, other)
				}
			}
			coll, err := ebpf.NewCollection(spec)
			if err == nil {
				coll.Close()
				t.Fatal("the verifier accepted the program")
			}
			var ve *ebpf.VerifierError
			if !errors.As(err, &ve) {
				t.Fatalf("not a verifier error: %v", err)
			}
			log := fmt.Sprintf("%+v", ve)
			if os.Getenv("SAVE") == "1" {
				os.MkdirAll("images/src", 0o755)
				os.WriteFile("images/src/verifier-"+name+".txt", []byte(log+"\n"), 0o644)
			}
			if !strings.Contains(log, want) {
				t.Fatalf("want %q in the verifier log, got:\n%s", want, log)
			}
			t.Logf("%v", ve) // the short form: the last lines of the log
		})
	}
}
