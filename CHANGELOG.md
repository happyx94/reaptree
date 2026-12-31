# Changelog

Notable changes to reaptree. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.3.0] - 2026-12-30

### Added

- `PIDsOnPort(port, proto)` returns the pids listening on a local TCP port, or bound to a UDP port,
  IPv4 and IPv6.
- `KillPort(port, proto)` kills each owner with everything it started, using `KillPID`. Your own
  process, its parents and pid 1 are skipped.
- On Linux a port held by another user's process returns `*PortOwnerError`, which matches
  `fs.ErrPermission`.

## [0.2.0] - 2026-12-29

### Changed

- golang.org/x/sys moves from v0.30.0 to v0.51.0, which clears GO-2026-5024. Current x/sys needs
  Go 1.26, so the minimum Go version goes from 1.22 to 1.26. No API changes. If you are stuck on an
  older Go, stay on v0.1.1.

## [0.1.1] - 2026-12-27

### Fixed

- `KillPID`, and `Signal` or `Kill` on a command without its own process group, no longer risk
  signalling a process that took over a pid after the process table was read. On Linux each process
  is opened as a pidfd (kernel 5.3+) and checked against its start time; without pidfds, and on
  macOS, the start time is checked again right before each signal.

## [0.1.0] - 2026-12-22

First release.

- `Start`, `Prepare`: run a command in its own process group (Unix) or Job Object (Windows).
- `Kill`, `Signal`: kill or signal the whole tree, including grandchildren that hold stdout/stderr
  open.
- `CommandContext`, `Cancel`: context cancellation that kills the tree, with an optional SIGTERM grace
  period.
- `KillPID`: walk the process table and kill a tree you did not start.

[Unreleased]: https://github.com/happyx94/reaptree/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/happyx94/reaptree/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/happyx94/reaptree/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/happyx94/reaptree/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/happyx94/reaptree/releases/tag/v0.1.0
