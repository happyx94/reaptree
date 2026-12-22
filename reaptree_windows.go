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
	"unsafe"

	"golang.org/x/sys/windows"
)

var gracefulSignal = os.Interrupt

// jobs maps a *exec.Cmd started with Start to its Job Object handle. The
// entry is removed, and the handle closed, by the first Kill.
var jobs sync.Map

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
	cmd.SysProcAttr.CreationFlags = flags
	if err != nil {
		return err
	}
	pid := cmd.Process.Pid
	job, jobErr := newJob(pid)
	if err := resume(pid); err != nil {
		if jobErr == nil {
			_ = windows.TerminateJobObject(job, 1)
			_ = windows.CloseHandle(job)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("reaptree: resume %d: %w", pid, err)
	}
	if jobErr == nil {
		jobs.Store(cmd, job)
	}
	// Without a job (for example a parent job that forbids nesting on old
	// Windows versions) Kill falls back to walking the process list.
	return nil
}

func newJob(pid int) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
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
	if n == 0 {
		return errors.New("no threads found")
	}
	return nil
}

func kill(cmd *exec.Cmd) error {
	if v, ok := jobs.LoadAndDelete(cmd); ok {
		job := v.(windows.Handle)
		err := windows.TerminateJobObject(job, 1)
		windows.CloseHandle(job)
		return err
	}
	return killUnprepared(cmd)
}

// killUnprepared kills a tree that is not in a job. The child is killed
// through os.Process, which holds a handle and so can never hit a reused
// pid. If it reports that the process was already waited for, the pid is
// stale and the descendants are left alone.
func killUnprepared(cmd *exec.Cmd) error {
	pid := cmd.Process.Pid
	root, rootErr := openInfo(pid)
	var kids []proc
	if rootErr == nil {
		if procs, err := snapshot(); err == nil {
			kids = descendants(procs, root)
		}
	}
	if err := cmd.Process.Kill(); errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return terminateAll(kids)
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
	return errUnsupportedSignal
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

func treeAlive(cmd *exec.Cmd) bool {
	v, ok := jobs.Load(cmd)
	if !ok {
		return true // unknown; Cancel waits the full grace period
	}
	var info jobBasicAccounting
	err := windows.QueryInformationJobObject(v.(windows.Handle), windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return err != nil || info.ActiveProcesses > 0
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
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return p, err
	}
	p.created = c.Nanoseconds()
	return p, nil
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

func terminate(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if err == windows.ERROR_INVALID_PARAMETER {
			return nil // gone
		}
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		var code uint32
		if windows.GetExitCodeProcess(h, &code) == nil && code != uint32(windows.STATUS_PENDING) {
			return nil // already exited (STILL_ACTIVE == STATUS_PENDING)
		}
		return err
	}
	return nil
}

func terminateAll(ps []proc) error {
	var firstErr error
	for _, p := range ps {
		if err := terminate(p.pid); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func killPID(pid int) error {
	root, err := openInfo(pid)
	if err != nil {
		if err == windows.ERROR_INVALID_PARAMETER {
			return nil
		}
		return err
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
		procs, err := snapshot()
		if err != nil {
			note(err)
		}
		for _, p := range found {
			procs = append(procs, p)
		}
		for _, d := range descendants(procs, root) {
			if _, ok := found[d.pid]; !ok {
				found[d.pid] = d
				order = append(order, d)
			}
		}
		progress := false
		for _, p := range order {
			if !killed[p.pid] {
				killed[p.pid] = true
				note(terminate(p.pid))
				progress = true
			}
		}
		if !progress || err != nil {
			break
		}
	}
	return firstErr
}
