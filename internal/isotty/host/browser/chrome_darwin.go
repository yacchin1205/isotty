package browser

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// macOS holds the program that started another responsible for what that
// one does: Chrome's own writes to its bundle were refused as isotty's,
// with a notice to the human, and a page's request for the camera would
// be shown as isotty's. A program started with posix_spawn can be made
// responsible for itself, which os/exec, that forks, cannot ask for. The
// functions are libSystem's, looked up by name: Go binaries for macOS are
// linked against it with or without cgo.

//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"

var libc_dlsym_trampoline_addr uintptr

//go:linkname syscall_syscall6 syscall.syscall6
func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

const (
	rtldDefault = ^uintptr(1) // RTLD_DEFAULT, (void *)-2
	// POSIX_SPAWN_CLOEXEC_DEFAULT: the child gets only the descriptors
	// the file actions name.
	spawnCloexecDefault = 0x4000
	// POSIX_SPAWN_SETPGROUP: the child is in a process group of its own,
	// by which close kills what is left of it.
	spawnSetPgroup = 0x0002
)

// spawning holds what libSystem reads and writes through addresses the
// calls give it as numbers: pinned, so that it is on the heap, which
// does not move, and stays until the spawn is over.
type spawning struct {
	runtime.Pinner
}

func (s *spawning) cString(text string) *byte {
	b := append([]byte(text), 0)
	s.Pin(&b[0])
	return &b[0]
}

// libSystem returns the address of one of its functions.
func (s *spawning) libSystem(name string) (uintptr, error) {
	address, _, _ := syscall_syscall6(libc_dlsym_trampoline_addr, rtldDefault, uintptr(unsafe.Pointer(s.cString(name))), 0, 0, 0, 0)
	if address == 0 {
		return 0, fmt.Errorf("this macOS has no %s", name)
	}
	return address, nil
}

// call runs a function of libSystem that returns an error number, an int.
func (s *spawning) call(name string, args ...uintptr) error {
	fn, err := s.libSystem(name)
	if err != nil {
		return err
	}
	var a [6]uintptr
	copy(a[:], args)
	result, _, _ := syscall_syscall6(fn, a[0], a[1], a[2], a[3], a[4], a[5])
	if code := int32(result); code != 0 {
		return fmt.Errorf("%s: %w", name, syscall.Errno(code))
	}
	return nil
}

// start runs the browser as responsible for itself, with the pipe on the
// descriptors Chrome reads its commands from and writes its answers to,
// 3 and 4, and nothing else of isotty's open in it.
func (c *chrome) start(path string, args []string) error {
	commandsRead, commandsWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	answersRead, answersWrite, err := os.Pipe()
	if err != nil {
		commandsRead.Close()
		commandsWrite.Close()
		return err
	}
	pid, err := spawnDisclaimed(path, args, commandsRead, answersWrite)
	commandsRead.Close()
	answersWrite.Close()
	if err == nil {
		c.process, err = os.FindProcess(pid)
	}
	if err != nil {
		commandsWrite.Close()
		answersRead.Close()
		return err
	}
	c.in, c.out, c.outFile = commandsWrite, bufio.NewReaderSize(answersRead, 1<<16), answersRead
	return nil
}

func spawnDisclaimed(path string, args []string, commands, answers *os.File) (int, error) {
	// A pipe's end numbered 3 or 4 would be overwritten by the other's
	// move there before its own.
	if commands.Fd() <= 4 || answers.Fd() <= 4 {
		return 0, errors.New("the pipe to the browser took a descriptor Chrome reads as its own")
	}
	var s spawning
	defer s.Unpin()
	// The attributes and the file actions are pointers the library
	// allocates behind.
	state := new(struct {
		attr, actions uintptr
		pid           int32
	})
	s.Pin(state)
	attr, actions := uintptr(unsafe.Pointer(&state.attr)), uintptr(unsafe.Pointer(&state.actions))
	if err := s.call("posix_spawnattr_init", attr); err != nil {
		return 0, err
	}
	defer s.call("posix_spawnattr_destroy", attr)
	if err := s.call("posix_spawn_file_actions_init", actions); err != nil {
		return 0, err
	}
	defer s.call("posix_spawn_file_actions_destroy", actions)
	if err := s.call("responsibility_spawnattrs_setdisclaim", attr, 1); err != nil {
		return 0, err
	}
	if err := s.call("posix_spawnattr_setflags", attr, spawnCloexecDefault|spawnSetPgroup); err != nil {
		return 0, err
	}
	if err := s.call("posix_spawnattr_setpgroup", attr, 0); err != nil {
		return 0, err
	}
	null := uintptr(unsafe.Pointer(s.cString(os.DevNull)))
	for fd, flag := range []int{syscall.O_RDONLY, syscall.O_WRONLY, syscall.O_WRONLY} {
		if err := s.call("posix_spawn_file_actions_addopen", actions, uintptr(fd), null, uintptr(flag), 0); err != nil {
			return 0, err
		}
	}
	for fd, file := range map[uintptr]*os.File{3: commands, 4: answers} {
		if err := s.call("posix_spawn_file_actions_adddup2", actions, file.Fd(), fd); err != nil {
			return 0, err
		}
	}
	vector := func(values []string) uintptr {
		pointers := make([]*byte, len(values)+1)
		for i, value := range values {
			pointers[i] = s.cString(value)
		}
		s.Pin(&pointers[0])
		return uintptr(unsafe.Pointer(&pointers[0]))
	}
	program := uintptr(unsafe.Pointer(s.cString(path)))
	err := s.call("posix_spawn", uintptr(unsafe.Pointer(&state.pid)), program, actions, attr, vector(append([]string{path}, args...)), vector(os.Environ()))
	runtime.KeepAlive(commands)
	runtime.KeepAlive(answers)
	if err != nil {
		return 0, err
	}
	return int(state.pid), nil
}
