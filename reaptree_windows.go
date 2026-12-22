// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	jobObjectMsgActiveProcessZero = 4   // JOB_OBJECT_MSG_ACTIVE_PROCESS_ZERO
	stillActive                   = 259 // STILL_ACTIVE
)

// jobState is the Job Object of a command started with Start. The handle is
// closed once, either by Kill or when the job's last process exits.
type jobState struct {
	cmd *exec.Cmd
	key uintptr

	mu     sync.Mutex
	h      windows.Handle
	closed bool
}

// terminate kills every process in the job and closes the handle.
func (j *jobState) terminate() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	err := windows.TerminateJobObject(j.h, 1)
	windows.CloseHandle(j.h)
	j.closed = true
	return err
}

// release closes the handle without killing anything. Only used once the
// job has no processes left.
func (j *jobState) release() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.closed {
		windows.CloseHandle(j.h)
		j.closed = true
	}
}

func (j *jobState) alive() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return false
	}
	var info jobBasicAccounting
	err := windows.QueryInformationJobObject(j.h, windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return err != nil || info.ActiveProcesses > 0
}

var (
	jobs    sync.Map // *exec.Cmd -> *jobState
	jobKeys sync.Map // completion key -> *jobState

	portOnce sync.Once
	port     windows.Handle
	portErr  error

	keyMu   sync.Mutex
	lastKey uintptr
)

// completionPort returns the process-wide IO completion port that all jobs
// report to. One goroutine reads it and releases jobs whose last process
// has exited.
func completionPort() (windows.Handle, error) {
	portOnce.Do(func() {
		port, portErr = windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
		if portErr == nil {
			go watchJobs(port)
		}
	})
	return port, portErr
}

func watchJobs(port windows.Handle) {
	for {
		var msg uint32
		var key uintptr
		var ov *windows.Overlapped
		if err := windows.GetQueuedCompletionStatus(port, &msg, &key, &ov, windows.INFINITE); err != nil {
			continue
		}
		if msg != jobObjectMsgActiveProcessZero {
			continue
		}
		if v, ok := jobKeys.LoadAndDelete(key); ok {
			j := v.(*jobState)
			jobs.CompareAndDelete(j.cmd, j)
			j.release()
		}
	}
}

// jobAssociateCompletionPort mirrors JOBOBJECT_ASSOCIATE_COMPLETION_PORT.
type jobAssociateCompletionPort struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

// jobBasicAccounting mirrors JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
type jobBasicAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

func start(cmd *exec.Cmd) error {
	flags := cmd.SysProcAttr.CreationFlags
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	err := cmd.Start()
	cmd.SysProcAttr.CreationFlags = flags &^ windows.CREATE_SUSPENDED
	if err != nil {
		return err
	}
	pid := cmd.Process.Pid
	j, jobErr := newJob(cmd)
	if jobErr == nil {
		// Store before resuming so a Kill racing with Start sees the job.
		jobs.Store(cmd, j)
	}
	if err := resume(pid); err != nil {
		if jobErr == nil {
			jobs.CompareAndDelete(cmd, j)
			jobKeys.Delete(j.key)
			_ = j.terminate()
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("reaptree: resume %d: %w", pid, err)
	}
	// If newJob failed, Kill falls back to walking the process list.
	return nil
}

func newJob(cmd *exec.Cmd) (*jobState, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	j := &jobState{cmd: cmd, h: h}
	fail := func(err error) (*jobState, error) {
		windows.CloseHandle(h)
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fail(err)
	}
	// Auto-release is best effort: without a port the job lives until Kill.
	if p, err := completionPort(); err == nil {
		keyMu.Lock()
		lastKey++
		j.key = lastKey
		keyMu.Unlock()
		assoc := jobAssociateCompletionPort{CompletionKey: j.key, CompletionPort: p}
		if _, err := windows.SetInformationJobObject(h, windows.JobObjectAssociateCompletionPortInformation,
			uintptr(unsafe.Pointer(&assoc)), uint32(unsafe.Sizeof(assoc))); err == nil {
			jobKeys.Store(j.key, j)
		}
	}
	ph, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		jobKeys.Delete(j.key)
		return fail(err)
	}
	defer windows.CloseHandle(ph)
	if err := windows.AssignProcessToJobObject(h, ph); err != nil {
		jobKeys.Delete(j.key)
		return fail(err)
	}
	return j, nil
}

// resume resumes the threads of a process created with CREATE_SUSPENDED.
func resume(pid int) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	n := 0
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != uint32(pid) {
			continue
		}
		th, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(th)
		windows.CloseHandle(th)
		if err != nil {
			return err
		}
		n++
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return err
	}
	if n == 0 {
		return errors.New("no threads found")
	}
	return nil
}

func lookupJob(cmd *exec.Cmd) *jobState {
	if v, ok := jobs.Load(cmd); ok {
		return v.(*jobState)
	}
	return nil
}

func kill(cmd *exec.Cmd) error {
	if v, ok := jobs.LoadAndDelete(cmd); ok {
		j := v.(*jobState)
		jobKeys.Delete(j.key)
		return j.terminate()
	}
	return killUnprepared(cmd)
}

// processDone reports whether cmd's process has been waited for. After that
// its pid may belong to someone else. Wait releases the process handle, and
// os.Process then reports EINVAL instead of os.ErrProcessDone.
func processDone(cmd *exec.Cmd) bool {
	return waitedErr(cmd.Process.Signal(syscall.Signal(0)))
}

func waitedErr(err error) bool {
	return errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.EINVAL)
}

// killUnprepared kills a tree that is not in a job. The child is killed
// through os.Process, which holds a handle and so can never hit a reused
// pid. Once the child has been waited for its pid is stale, and the
// descendants are left alone.
func killUnprepared(cmd *exec.Cmd) error {
	if processDone(cmd) {
		return nil
	}
	kids, _ := treeSnapshot(cmd.Process.Pid)
	err := cmd.Process.Kill()
	if waitedErr(err) {
		return nil // waited for while we were looking
	}
	if err != nil && exited(cmd.Process.Pid) {
		err = nil // exited but not waited for yet
	}
	if kerr := terminateAll(kids); err == nil {
		err = kerr
	}
	return err
}

// exited reports whether pid has exited. Only meaningful while os.Process
// still holds a handle to it, so the pid cannot have been reused.
func exited(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code != stillActive
}

// treeSnapshot returns pid's descendants with their creation times.
func treeSnapshot(pid int) ([]proc, error) {
	root, err := openInfo(pid)
	if err != nil {
		return nil, err
	}
	procs, err := snapshot()
	if err != nil {
		return nil, err
	}
	return descendants(procs, root), nil
}

func signal(cmd *exec.Cmd, sig os.Signal) error {
	switch sig {
	case os.Kill:
		return kill(cmd)
	case os.Interrupt:
		if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
			return errors.New("reaptree: os.Interrupt needs a prepared command")
		}
		return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid))
	}
	return unsupportedSignal(sig)
}

func stopGracefully(cmd *exec.Cmd, grace time.Duration) error {
	if j := lookupJob(cmd); j != nil {
		if err := signal(cmd, os.Interrupt); err != nil {
			return kill(cmd)
		}
		go func() {
			pollUntil(grace, j.alive)
			_ = kill(cmd)
		}()
		return nil
	}
	// No job: remember the tree now, while the child's pid is still valid.
	// After grace the child may have been waited for and its pid reused.
	root, err := openInfo(cmd.Process.Pid)
	if err != nil {
		return kill(cmd)
	}
	kids, _ := treeSnapshot(cmd.Process.Pid)
	if processDone(cmd) {
		return kill(cmd) // waited for while we were looking; pid is stale
	}
	if err := signal(cmd, os.Interrupt); err != nil {
		return kill(cmd)
	}
	all := append([]proc{root}, kids...)
	go func() {
		pollUntil(grace, func() bool { return anyAlive(all) })
		_ = cmd.Process.Kill()
		_ = terminateAll(kids)
	}()
	return nil
}

type proc struct {
	pid     uint32
	ppid    uint32
	created int64 // 0 if unknown
}

// openInfo returns pid's creation time. It fails if the process is gone.
func openInfo(pid int) (proc, error) {
	p := proc{pid: uint32(pid)}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return p, err
	}
	defer windows.CloseHandle(h)
	p.created, err = creationTime(h)
	return p, err
}

func creationTime(h windows.Handle) (int64, error) {
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0, err
	}
	return c.Nanoseconds(), nil
}

func snapshot() ([]proc, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	var out []proc
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		p := proc{pid: pe.ProcessID, ppid: pe.ParentProcessID}
		if info, err := openInfo(int(pe.ProcessID)); err == nil {
			p.created = info.created
		}
		out = append(out, p)
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	return out, nil
}

// descendants returns root's descendants, parents first. Windows keeps a
// stale parent pid after the parent exits and pids get reused, so a process
// only counts as a child if it was created after its parent.
func descendants(procs []proc, root proc) []proc {
	children := make(map[uint32][]proc)
	for _, p := range procs {
		if p.pid != p.ppid {
			children[p.ppid] = append(children[p.ppid], p)
		}
	}
	var out []proc
	queue := []proc{root}
	seen := map[uint32]bool{root.pid: true}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, c := range children[parent.pid] {
			if seen[c.pid] || c.created == 0 || c.created < parent.created {
				continue
			}
			seen[c.pid] = true
			out = append(out, c)
			queue = append(queue, c)
		}
	}
	return out
}

// openSame opens p with the given access if it is still the same process,
// checked by creation time. It returns 0 if p is gone or its pid was reused.
func openSame(p proc, access uint32) (windows.Handle, error) {
	h, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid)
	if err != nil {
		if err == windows.ERROR_INVALID_PARAMETER {
			return 0, nil // gone
		}
		return 0, err
	}
	if p.created != 0 {
		if c, err := creationTime(h); err != nil || c != p.created {
			windows.CloseHandle(h)
			return 0, nil // pid reused
		}
	}
	return h, nil
}

func anyAlive(ps []proc) bool {
	for _, p := range ps {
		h, err := openSame(p, 0)
		if err != nil || h == 0 {
			continue
		}
		var code uint32
		ok := windows.GetExitCodeProcess(h, &code) == nil && code == stillActive
		windows.CloseHandle(h)
		if ok {
			return true
		}
	}
	return false
}

func terminate(p proc) error {
	h, err := openSame(p, windows.PROCESS_TERMINATE)
	if err != nil || h == 0 {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		var code uint32
		if windows.GetExitCodeProcess(h, &code) == nil && code != stillActive {
			return nil // already exited
		}
		return err
	}
	return nil
}

func terminateAll(ps []proc) error {
	var firstErr error
	for _, p := range ps {
		if err := terminate(p); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ancestors returns the pids of the calling process and its ancestors.
func ancestors(procs []proc) map[uint32]bool {
	byPID := make(map[uint32]proc, len(procs))
	for _, p := range procs {
		byPID[p.pid] = p
	}
	// The direct parent is always refused, even if the chain below breaks.
	out := map[uint32]bool{uint32(os.Getpid()): true, uint32(os.Getppid()): true}
	cur, ok := byPID[uint32(os.Getpid())]
	for i := 0; ok && i < 1000; i++ {
		parent, found := byPID[cur.ppid]
		if !found || parent.pid == cur.pid || parent.created == 0 || parent.created > cur.created {
			break
		}
		out[parent.pid] = true
		cur = parent
	}
	return out
}

func killPID(pid int) error {
	root, err := openInfo(pid)
	if err != nil {
		if err == windows.ERROR_INVALID_PARAMETER {
			return nil
		}
		return err
	}
	procs, err := snapshot()
	if err != nil {
		return err
	}
	mine := ancestors(procs)
	if mine[root.pid] {
		return errors.New("reaptree: refusing to kill a tree that contains the calling process")
	}
	// Windows cannot freeze a tree, so kill parents first (a dead parent
	// cannot spawn more) and walk again to catch children created in
	// between. Dead processes stay in found so late children still link up.
	found := map[uint32]proc{root.pid: root}
	order := []proc{root}
	killed := map[uint32]bool{}
	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for round := 0; round < 10; round++ {
		for _, p := range found {
			procs = append(procs, p)
		}
		for _, d := range descendants(procs, root) {
			if _, ok := found[d.pid]; !ok && !mine[d.pid] {
				found[d.pid] = d
				order = append(order, d)
			}
		}
		progress := false
		for _, p := range order {
			if !killed[p.pid] {
				killed[p.pid] = true
				note(terminate(p))
				progress = true
			}
		}
		if !progress {
			break
		}
		if procs, err = snapshot(); err != nil {
			note(err)
			break
		}
	}
	return firstErr
}
