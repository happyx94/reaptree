# reaptree

[![Go Reference](https://pkg.go.dev/badge/github.com/happyx94/reaptree.svg)](https://pkg.go.dev/github.com/happyx94/reaptree)
[![CI](https://github.com/happyx94/reaptree/actions/workflows/ci.yml/badge.svg)](https://github.com/happyx94/reaptree/actions/workflows/ci.yml)

Kill a whole process tree from Go's os/exec, on Linux, macOS and Windows.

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

Needs Go 1.22 or newer. The only dependency is `golang.org/x/sys`.

## Usage

Cancel a context, kill the tree:

```go
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()

cmd := reaptree.CommandContext(ctx, "npm", "run", "dev")
cmd.Stdout = os.Stdout
err := cmd.Run() // on timeout npm, node and everything under them are killed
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

SIGTERM first, SIGKILL if it is still running 5 seconds later:

```go
cmd := reaptree.CommandContext(ctx, "./server")
cmd.Cancel = reaptree.Cancel(cmd, 5*time.Second)
cmd.WaitDelay = 10 * time.Second
```

A process you did not start:

```go
err := reaptree.KillPID(pid)
```

## API

| Function | What it does |
| --- | --- |
| `Prepare(cmd)` | Set up `cmd.SysProcAttr` before `cmd.Start`/`cmd.Run`. |
| `Start(cmd)` | `Prepare` + `cmd.Start`. On Windows also puts the tree in a Job Object. |
| `Kill(cmd)` | Kill the child and all descendants. Fine to call after `Wait`. |
| `Signal(cmd, sig)` | Send a signal to the whole tree. |
| `CommandContext(ctx, name, args...)` | `exec.CommandContext` whose cancel kills the tree. |
| `Cancel(cmd, grace)` | A `cmd.Cancel` func: polite signal, then kill after `grace`. |
| `KillPID(pid)` | Walk the process table and kill pid and its descendants. |

Processes that already exited are not an error.

## How it works

- **Linux, macOS, BSDs:** `Prepare` sets `Setpgid`, so the child leads a new
  process group and its descendants join it. `Kill` sends SIGKILL to the
  group. `KillPID` reads `/proc` on Linux, `sysctl kern.proc.all` on macOS and
  `ps` elsewhere; it SIGSTOPs the whole tree before killing it so nothing can
  fork in between.
- **Windows:** `Start` creates the child suspended, assigns it to a Job Object
  with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, then resumes it. Every
  descendant is in the job from the start and `Kill` terminates the job.
  `KillPID` walks a Toolhelp snapshot, using process creation times to skip
  stale parent pids.

## Limits

- On Unix a descendant that calls `setsid` or `setpgid` (daemons, shells with
  job control) leaves the group and is not killed by `Kill`.
- If your Go process is killed with SIGKILL, the Unix process group keeps
  running. On Windows the job closes with your process and the tree dies with
  it. If you need children to outlive your process on Windows, don't use
  `Start`.
- On Windows a command run with `cmd.Run`/`cmd.Start` instead of
  `reaptree.Start` has no job; `Kill` falls back to walking the process list,
  which only works while the child has not been waited for.
- On Windows `Signal` supports `os.Kill` and `os.Interrupt` (sent as
  CTRL_BREAK_EVENT, which needs a console shared with the child).

## See also

- [reap-tree](https://github.com/happyx94/reap-tree): the same thing for Node.js.

## License

Apache-2.0. Copyright 2026 happyx94.
