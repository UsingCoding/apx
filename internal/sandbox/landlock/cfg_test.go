package landlock

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	ll "github.com/landlock-lsm/go-landlock/landlock"

	"github.com/UsingCoding/apx/internal/sandbox"
)

func TestFsRules_SystemPathsPresent(t *testing.T) {
	rules, err := fsRules(context.Background(), sandbox.Policy{}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)

	strs := rulesStr(rules)

	// Verify count covers at least system paths that exist on this machine.
	assert.Greater(t, len(rules), 0)

	// Check a representative subset of system RO paths.
	for _, p := range []string{"/usr", "/etc"} {
		if _, statErr := os.Stat(p); statErr == nil {
			assert.True(t, containsPath(strs, p), "expected rule for system RO path %s", p)
		}
	}

	// Check a representative subset of system RW paths.
	for _, p := range []string{"/tmp", "/dev"} {
		if _, statErr := os.Stat(p); statErr == nil {
			assert.True(t, containsPath(strs, p), "expected rule for system RW path %s", p)
		}
	}
}

func TestFsRules_WorkdirPresent(t *testing.T) {
	wd, err := os.Getwd()
	assert.NoError(t, err)
	if err != nil {
		return
	}

	rules, err := fsRules(context.Background(), sandbox.Policy{}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, wd), "expected rule for working directory %s", wd)
}

func TestFsRules_PolicyROPathsIncluded(t *testing.T) {
	// Use /tmp which is guaranteed to exist on any Linux/macOS machine.
	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			ROPaths: []string{"/tmp"},
		},
	}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, "/tmp"), "expected rule for policy RO path /tmp")
}

func TestFsRules_PolicyRWPathsIncluded(t *testing.T) {
	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			RWPaths: []string{"/tmp"},
		},
	}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, "/tmp"), "expected rule for policy RW path /tmp")
}

func TestFsRules_HomeDirReadDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	homeDir, err := os.UserHomeDir()
	assert.NoError(t, err)
	if err != nil {
		return
	}

	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			Home: &sandbox.Home{},
		},
	}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, homeDir), "expected ReadDir rule for home directory %s", homeDir)
}

func TestFsRules_FullDiskReadAccess(t *testing.T) {
	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			FullDiskReadAccess: true,
		},
	}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, "/"), "expected RODirs('/') rule when FullDiskReadAccess is set")
}

func TestFsRules_NonExistentPathSkipped(t *testing.T) {
	const ghost = "/nonexistent/apx/test/path"

	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			ROPaths: []string{ghost},
		},
	}, abiWithoutRefer, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.False(t, containsPath(strs, ghost), "non-existent path should be skipped")
}

func TestFsRules_RWDirReferOnReferABI(t *testing.T) {
	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			RWPaths: []string{"/tmp"},
		},
	}, referABI, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, "/tmp"), "expected rule for policy RW path /tmp")
	assert.True(t, containsReferRule(strs, "/tmp"), "expected refer right on RW dir rule for /tmp")
}

func TestFsRules_RWDirNoReferOnABIBeforeRefer(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			RWPaths: []string{"/tmp"},
		},
	}, abiWithoutRefer, logger)
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, "/tmp"), "expected rule for policy RW path /tmp")
	assert.False(t, containsReferRule(strs, "/tmp"), "refer right must not be granted on kernels without REFER support")
	assert.Contains(t, logBuf.String(), "refer", "expected debug log about unsupported refer right")
}

func TestFsRules_RWDirReferOnReferABINotLogged(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			RWPaths: []string{"/tmp"},
		},
	}, referABI, logger)
	assert.NoError(t, err)
	if err != nil {
		return
	}

	assert.True(t, containsReferRule(rulesStr(rules), "/tmp"), "expected refer right on RW dir rule for /tmp")
	assert.Empty(t, logBuf.String(), "no refer debug log expected when refer is granted")
}

func TestFsRules_RODirNoRefer(t *testing.T) {
	// /usr is a system RO path, present on any Linux/macOS machine and
	// never added to RW paths.
	rules, err := fsRules(context.Background(), sandbox.Policy{
		Filesystem: sandbox.Filesystem{
			ROPaths: []string{"/usr"},
		},
	}, referABI, discardLogger())
	assert.NoError(t, err)
	if err != nil {
		return
	}

	strs := rulesStr(rules)
	assert.True(t, containsPath(strs, "/usr"), "expected rule for policy RO path /usr")
	assert.False(t, containsReferRule(strs, "/usr"), "refer right must not be granted on RO dirs")
}

// referABI is the minimal Landlock ABI version which supports the refer right.
const referABI = 2

// abiWithoutRefer is a Landlock ABI version without refer right support.
const abiWithoutRefer = 1

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// rulesStr returns the fmt.Sprintf representation of each rule.
func rulesStr(rules []ll.FSRule) []string {
	out := make([]string, len(rules))
	for i, r := range rules {
		out[i] = r.String()
	}
	return out
}

// containsPath returns true when at least one rule string contains path.
func containsPath(strs []string, path string) bool {
	for _, s := range strs {
		if strings.Contains(s, path) {
			return true
		}
	}
	return false
}

// containsReferRule returns true when at least one rule grants the refer
// access right for path.
func containsReferRule(strs []string, path string) bool {
	for _, s := range strs {
		if strings.Contains(s, "refer") && strings.Contains(s, path) {
			return true
		}
	}
	return false
}
