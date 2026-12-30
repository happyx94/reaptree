# reaptree

[![Go Reference](https://pkg.go.dev/badge/github.com/happyx94/reaptree.svg)](https://pkg.go.dev/github.com/happyx94/reaptree)
[![CI](https://github.com/happyx94/reaptree/actions/workflows/ci.yml/badge.svg)](https://github.com/happyx94/reaptree/actions/workflows/ci.yml)

Kill a whole process tree from Go's os/exec, or free a port, on Linux, macOS
and Windows.

`cmd.Process.Kill()` and `exec.CommandContext` only kill the direct child.
Whatever it started (`sh -c`, `npm run dev`, a test server) keeps running, and
if it inherited stdout or stderr, `cmd.Wait()` hangs until it exits
([golang/go#23019](https://github.com/golang/go/issues/23019)). reaptree starts
the child in its own process group (Unix) or Job Object (Windows) and kills
all of it.

## Install

```
go get github.com/happyx94/reaptree
```

Needs Go 1.26 or newer. The only dependency is `golang.org/x/sys`.

## Usage

Cancel a context, kill the tree:

```go
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()

cmd := reaptree.CommandContext(ctx, "npm", "run", "dev")
cmd.Stdout = os.Stdout
if err := reaptree.Start(cmd); err != nil {
	return err
}
defer reaptree.Kill(cmd)
err := cmd.Wait() // on timeout npm, node and everything under them are killed
```

Stop it yourself:

```go
cmd := exec.Command("sh", "-c", "sleep 100 & sleep 100")
if err := reaptree.Start(cmd); err != nil {
	return err
}
// ...
if err := reaptree.Kill(cmd); err != nil {
	return err
}
_ = cmd.Wait()
```

Call `Kill` when you are done even if the child exited on its own: it cleans
up leftovers and releases the Windows job. `defer reaptree.Kill(cmd)` works.

SIGTERM first, SIGKILL if it is still running 5 seconds later:

```go
cmd := reaptree.CommandContext(ctx, "./server")
cmd.Cancel = reaptree.Cancel(cmd, 5*time.Second)
cmd.WaitDelay = 10 * time.Second
err := reaptree.Start(cmd)
```

A process you did not start:

```go
err := reaptree.KillPID(pid)
```

Free a port, killing whatever listens on it and everything it started:

```go
killed, err := reaptree.KillPort(3000, reaptree.TCP) // [4312]
pids, err := reaptree.PIDsOnPort(5353, reaptree.UDP) // only look
```

## API

| Function | What it does |
| --- | --- |
| `Prepare(cmd)` | Set up `cmd.SysProcAttr` before `cmd.Start`/`cmd.Run`. |
| `Start(cmd)` | `Prepare` + `cmd.Start`. On Windows also puts the tree in a Job Object. |
| `Kill(cmd)` | Kill the child and all descendants. Fine to call soon after `Wait` for commands started with `Start`/`Prepare`. |
| `Signal(cmd, sig)` | Send a signal to the whole tree. |
| `CommandContext(ctx, name, args...)` | `exec.CommandContext` whose cancel kills the tree. Run it with `Start` + `Wait`. |
| `Cancel(cmd, grace)` | A `cmd.Cancel` func: polite signal, then kill after `grace`. Needs a prepared command. |
| `KillPID(pid)` | Walk the process table and kill pid and its descendants. Refuses its own process tree and pid 1. |
| `PIDsOnPort(port, proto)` | Pids listening on a local TCP port, or bound to a UDP port, IPv4 and IPv6. |
| `KillPort(port, proto)` | `KillPID` for each of those owners. Returns the owners it killed. |

Processes that already exited are not an error.

## How it works

Linux, macOS and Windows are tested in CI. BSD and other Unix are best
effort: same process group code, with the process table read through `ps`.

- **Linux, macOS, other Unix:** `Prepare` sets `Setpgid`, so the child
  leads a new process group and its descendants join it. `Kill` sends SIGKILL to the
  group. `KillPID` reads `/proc` on Linux, `sysctl kern.proc.all` on macOS and
  `ps` elsewhere; it SIGSTOPs the whole tree before killing it so nothing can
  fork in between. A pid can be reused between reading the table and sending
  a signal, so on Linux each process is pinned with a pidfd (kernel 5.3+)
  and signalled through it. On macOS, and on Linux without pidfds, the start
  time from the table is checked again right before each signal. Other Unix
  still relies on the parent pid check alone.
- **Windows:** `Start` creates the child suspended, assigns it to a Job Object
  with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, then resumes it. Every
  descendant is in the job from the start and `Kill` terminates the job. The
  job is released when its last process exits, but Windows does not
  guarantee that notification, so still defer `Kill`.
  `KillPID` walks a Toolhelp snapshot, using process creation times to skip
  stale parent pids.
- **Ports:** Linux reads `/proc/net` and `/proc/<pid>/fd` and needs no tools;
  it tries `lsof` only when `/proc/net` can't be read or an owner is hidden.
  macOS and other Unix run `lsof` with fixed arguments (stock FreeBSD needs
  it installed). Windows calls
  `GetExtendedTcpTable` and `GetExtendedUdpTable`. No shell is involved, and
  only exact local port matches count: a client connected to 3000, or port
  30000, is not an owner of 3000.

## Limits

- On Unix a descendant that calls `setsid` or `setpgid` (daemons, shells with
  job control) leaves the group and is not killed by `Kill`.
- On Unix the process group keeps running when your Go process exits, for
  any reason. Kill it before exiting. On Windows the job closes with your
  process and the tree dies with it. If you need children to outlive your
  process on Windows, don't use `Start`.
- `Pdeathsig` is not set on Linux. It fires when the OS thread that started
  the child exits, which the Go runtime does on its own schedule, and it only
  reaches the direct child.
- If `SysProcAttr.Pgid` is set to join another process's group, that group
  is not ours, and `Kill` walks the process table instead.
- On Windows a command run with `cmd.Run`/`cmd.Start` instead of
  `reaptree.Start` has no job; `Kill` falls back to walking the process list,
  which only works while the child has not been waited for.
- On Windows `Signal` supports `os.Kill` and `os.Interrupt` (sent as
  CTRL_BREAK_EVENT, which needs a console shared with the child). The child
  is started with CREATE_NEW_PROCESS_GROUP, so it ignores Ctrl+C typed in
  the console.
- `Cancel` with a grace period on Windows without a job (`cmd.Run`) kills
  the tree as it was when the signal was sent.
- `KillPort` kills the owner and what it started, not the owner's parent.
  Owners that are your own process or one of its parents are skipped, and
  so is pid 1 (systemd or launchd socket activation).
- A port held by another user's process: on Linux `PIDsOnPort` returns a
  `*PortOwnerError` (it matches `fs.ErrPermission`). With `lsof` the port
  reads as free unless you run as root. Windows lists every owner, and
  killing one you can't open fails. The System process (pid 4) holds ports
  like 80 and 445 for `http.sys` services and can't be killed.

## See also

- [reap-tree](https://github.com/happyx94/reap-tree): the same thing for Node.js, including `killPort`.

## License

Apache-2.0. Copyright 2026 happyx94.
