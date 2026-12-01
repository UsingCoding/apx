package landlock

import (
	"context"
	"log/slog"
	"os"

	ll "github.com/landlock-lsm/go-landlock/landlock"
	llsyscall "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"github.com/pkg/errors"
	"github.com/samber/lo"

	"github.com/UsingCoding/apx/internal/sandbox"
)

var (
	// systemROPaths are paths that must be readable for basic process execution.
	// These are always granted read-only access.
	systemROPaths = []string{
		"/usr",
		"/bin",
		"/sbin",
		"/lib",
		"/lib64",
		"/etc",
		"/proc",
		"/run",
		"/sys",
	}
	// systemRWPaths are paths that require read-write access for basic process
	// execution
	systemRWPaths = []string{
		"/var",
		"/tmp",
		"/dev",
	}
)

// minReferABI is the minimal Landlock ABI version supporting the refer
// access right (kernel 5.19).
const minReferABI = 2

func applyLandlock(ctx context.Context, p sandbox.Policy, logger *slog.Logger) error {
	rules, err := fsRules(ctx, p, landlockABIVersion(), logger)
	if err != nil {
		return errors.Wrap(err, "make rules for FS")
	}

	cfg := ll.V5.BestEffort()

	err = cfg.RestrictPaths(lo.Map(
		rules,
		func(r ll.FSRule, _ int) ll.Rule {
			return r
		},
	)...)
	if err != nil {
		return errors.Wrap(err, "restrict fs")
	}

	if p.Network.Deny {
		// Landlock (V4+) can only restrict TCP bind/connect. UDP and other
		// protocols are not covered by Landlock's network restriction.
		// Calling RestrictNet with no rules blocks all TCP bind and connect.
		err = cfg.RestrictNet()
		if err != nil {
			return errors.Wrap(err, "restrict net")
		}
	}

	logger.DebugContext(ctx, "landlock applied", slog.String("config", cfg.String()))

	return nil
}

// fsRules builds landlock FS rules for the policy.
// abi is the kernel Landlock ABI version, it controls refer right granting.
func fsRules(ctx context.Context, p sandbox.Policy, abi int, logger *slog.Logger) ([]ll.FSRule, error) {
	p.Filesystem.ROPaths = append(p.Filesystem.ROPaths, systemROPaths...)
	p.Filesystem.RWPaths = append(p.Filesystem.RWPaths, systemRWPaths...)

	wd, err := os.Getwd()
	if err != nil {
		return nil, errors.Wrap(err, "current working directory")
	}

	p.Filesystem.RWPaths = append(p.Filesystem.RWPaths, wd)

	var rules []ll.FSRule

	if p.Filesystem.Home != nil && !p.Filesystem.Home.DisallowList {
		homeDir, err2 := os.UserHomeDir()
		if err2 != nil {
			return nil, errors.Wrap(err2, "user home directory")
		}
		rules = append(rules, ll.PathAccess(ll.AccessFSSet(llsyscall.AccessFSReadDir), homeDir))
	}

	lo.ForEach(p.Filesystem.ROPaths, func(p string, _ int) {
		// ignore err, if path not exists or incorrect - skip it
		stat, _ := os.Stat(p)
		if stat != nil {
			switch stat.IsDir() {
			case true:
				rules = append(rules, ll.RODirs(p))
			default:
				rules = append(rules, ll.ROFiles(p))
			}
		}
	})
	lo.ForEach(p.Filesystem.RWPaths, func(p string, _ int) {
		// ignore err, if path not exists or incorrect - skip it
		stat, _ := os.Stat(p)
		if stat != nil {
			switch stat.IsDir() {
			case true:
				rules = append(rules, rwDirRule(ctx, p, abi, logger))
			default:
				rules = append(rules, ll.RWFiles(p))
			}
		}
	})
	if len(p.Filesystem.DenyPaths) > 0 {
		logger.DebugContext(
			ctx,
			"landlock: DenyPaths are naturally excluded from the allowlist",
			slog.Any("denyPaths", p.Filesystem.DenyPaths),
		)
	}

	if p.Filesystem.FullDiskReadAccess {
		rules = append(rules, ll.RODirs("/"))
	}

	return rules, nil
}

// landlockABIVersion returns the kernel Landlock ABI version,
// 0 when Landlock is unavailable.
func landlockABIVersion() int {
	// Both linux and non-linux implementations return -1 version on error,
	// so the version alone is enough to detect unavailability.
	v, _ := llsyscall.LandlockGetABIVersion()
	if v < 1 {
		return 0
	}
	return v
}

// rwDirRule grants read-write access for dir, plus the refer right
// (cross-directory rename and link) on Landlock ABI v2+ kernels.
// On older kernels refer must not be requested: best effort mode would
// silently drop the whole ruleset.
func rwDirRule(ctx context.Context, dir string, abi int, logger *slog.Logger) ll.FSRule {
	if abi >= minReferABI {
		return ll.RWDirs(dir).WithRefer()
	}

	logger.DebugContext(
		ctx,
		"landlock: kernel ABI does not support refer right, cross-directory renames and links will be denied with EXDEV",
		slog.String("dir", dir),
		slog.Int("abi", abi),
		slog.Int("minReferABI", minReferABI),
	)

	return ll.RWDirs(dir)
}
