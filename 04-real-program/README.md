# 4. Write your first eBPF program in C and Go

Article: "eBPF for developers: write your first eBPF program in C and Go".

The script `tcp-wait.bt` of chapter 2 becomes a real program: the kernel side in C, a loader in Go with the library `cilium/ebpf`.

## Files

- `bpf/tcpwait.c`: the kernel side. Four probes, two hash maps, one ring buffer.
- `main.go`: the loader. It loads the program, attaches it and prints the events.
- `bpf/broken.c`: four small programs with one mistake each. The verifier of the kernel refuses all of them.
- `bpf/big_stack.c`: a fifth mistake that the compiler already refuses.
- `main_test.go`: three tests. They need root and run in the probe container.
- `check.sh`: builds, tests and runs the program against the lab.

`go generate` makes three more things that are not in the repository: `bpf/vmlinux.h` (the types of your kernel) and the compiled programs as `*_bpfel.go` and `*_bpfel.o`.

## Run the check

```
./04-real-program/check.sh
```

## Run it by hand

In the probe container:

```
cd /series/04-real-program
go generate ./...
go build -o /tmp/tcpwait .
/tmp/tcpwait -pid $(pgrep -xn orders)
```

Send three requests from your computer. Then stop the program with Ctrl-C. Your PID is different:

```
watching pid 18086, Ctrl-C to stop
remote port 5432: waited 0 ms
remote port 5432: waited 182 ms
remote port 8443: waited 1205 ms
remote port 5432: waited 0 ms
remote port 5432: waited 181 ms
remote port 8443: waited 1201 ms
remote port 5432: waited 0 ms
remote port 5432: waited 186 ms
remote port 8443: waited 1203 ms
dropped events: 0
```

Run the tests and read the messages of the verifier:

```
go test -v ./...
```

## Good to know

- The four verifier messages: `invalid mem access 'map_value_or_null'`, `invalid mem access 'scalar'`, `Unreleased reference` and `infinite loop detected`.
- One test gives the ring buffer a single memory page and does not read it. Of 799 events 170 are kept and 629 are dropped. The program counts the drops.
- `-pid` is the PID as the kernel sees it. The probe container shares the PID namespace of the host, so `pgrep` gives the right number there.
