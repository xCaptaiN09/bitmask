//go:build linux

package sandbox

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	sysLandlockCreateRuleset = 444
	sysLandlockAddRule       = 445
	sysLandlockRestrictSelf  = 446

	landlockCreateRulesetVersion = 1 << 0
	landlockRulePathBeneath      = 1

	prSetNoNewPrivs = 38
)

// Landlock filesystem access rights (ABI v1..v3).
const (
	fsExecute    = 1 << 0
	fsWriteFile  = 1 << 1
	fsReadFile   = 1 << 2
	fsReadDir    = 1 << 3
	fsRemoveDir  = 1 << 4
	fsRemoveFile = 1 << 5
	fsMakeChar   = 1 << 6
	fsMakeDir    = 1 << 7
	fsMakeReg    = 1 << 8
	fsMakeSock   = 1 << 9
	fsMakeFifo   = 1 << 10
	fsMakeBlock  = 1 << 11
	fsMakeSym    = 1 << 12
	fsRefer      = 1 << 13 // ABI v2
	fsTruncate   = 1 << 14 // ABI v3
)

const allFSv1 = fsExecute | fsWriteFile | fsReadFile | fsReadDir | fsRemoveDir | fsRemoveFile |
	fsMakeChar | fsMakeDir | fsMakeReg | fsMakeSock | fsMakeFifo | fsMakeBlock | fsMakeSym

func abiVersion() int {
	r, _, errno := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, landlockCreateRulesetVersion)
	if errno != 0 {
		return 0
	}
	return int(r)
}

// Available reports whether the kernel supports Landlock (ABI >= 1).
func Available() bool { return abiVersion() >= 1 }

func handledAccess(abi int) uint64 {
	access := uint64(allFSv1)
	if abi >= 2 {
		access |= fsRefer
	}
	if abi >= 3 {
		access |= fsTruncate
	}
	return access
}

func createRuleset(abi int) (int, error) {
	// struct landlock_ruleset_attr with only handled_access_fs (8 bytes).
	attr := make([]byte, 8)
	binary.LittleEndian.PutUint64(attr, handledAccess(abi))
	r, _, errno := syscall.Syscall(sysLandlockCreateRuleset,
		uintptr(unsafe.Pointer(&attr[0])), uintptr(len(attr)), 0)
	if errno != 0 {
		return 0, fmt.Errorf("landlock_create_ruleset: %w", errno)
	}
	return int(r), nil
}

func addPathRule(rulesetFD int, path string, access uint64) error {
	f, err := os.Open(path)
	if err != nil {
		return err // missing optional roots are skipped by caller policy
	}
	defer f.Close()
	// struct landlock_path_beneath_attr is packed: u64 allowed_access + i32 parent_fd (12 bytes).
	attr := make([]byte, 12)
	binary.LittleEndian.PutUint64(attr[0:8], access)
	binary.LittleEndian.PutUint32(attr[8:12], uint32(f.Fd()))
	_, _, errno := syscall.Syscall6(sysLandlockAddRule,
		uintptr(rulesetFD), landlockRulePathBeneath,
		uintptr(unsafe.Pointer(&attr[0])), 0, 0, 0)
	if errno != 0 {
		return fmt.Errorf("landlock_add_rule %s: %w", path, errno)
	}
	return nil
}

// applyAndExec restricts the process then execs sh -c command in workDir.
func applyAndExec(workDir, command, mode string) error {
	abi := abiVersion()
	if abi < 1 {
		return fmt.Errorf("landlock unavailable on this kernel")
	}
	fd, err := createRuleset(abi)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)

	all := handledAccess(abi)
	readExec := uint64(fsExecute | fsReadFile | fsReadDir)
	if abi >= 2 {
		readExec |= fsRefer
	}

	// Read+execute everywhere.
	if err := addPathRule(fd, "/", readExec); err != nil {
		return err
	}
	// Full access on writable roots.
	for _, root := range writeRoots(workDir, mode) {
		if _, err := os.Stat(root); err != nil {
			continue
		}
		if err := addPathRule(fd, root, all); err != nil {
			return err
		}
	}
	// Device writes shells need.
	for _, dev := range []string{"/dev/null", "/dev/zero", "/dev/tty"} {
		if _, err := os.Stat(dev); err == nil {
			_ = addPathRule(fd, dev, fsWriteFile|fsReadFile)
		}
	}

	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("prctl no_new_privs: %w", errno)
	}
	if _, _, errno := syscall.Syscall(sysLandlockRestrictSelf, uintptr(fd), 0, 0); errno != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", errno)
	}
	if err := os.Chdir(workDir); err != nil {
		return err
	}
	return syscall.Exec("/bin/sh", []string{"sh", "-c", command}, os.Environ())
}