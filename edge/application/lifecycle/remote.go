package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// Remote configuration: each driver's configuration file is published as
// node metrics so a Primary Host can show it and, when allowed, replace it
// with an NCMD:
//
//	Drivers/<name>/Config          String  file content (writable in "write" mode)
//	Drivers/<name>/ConfigHash      String  short SHA-256 of the applied content
//	Drivers/<name>/ConfigRevision  Int64   configuration changes attempted
//	Drivers/<name>/ConfigResult    String  "applied" or "rejected: <reason>"
//
// A write is validated by the driver itself (ReloadConfig, with rollback).
// The file is only kept when the driver accepts it; otherwise the previous
// content is restored and the driver keeps running with it.

// RemoteMode selects what the Edge Node exposes of its driver files.
type RemoteMode string

const (
	// RemoteOff publishes nothing (default): files can hold credentials.
	RemoteOff RemoteMode = "off"
	// RemoteRead publishes the files read-only.
	RemoteRead RemoteMode = "read"
	// RemoteWrite publishes them and accepts replacements by NCMD.
	RemoteWrite RemoteMode = "write"
)

// MaxRemoteConfig bounds the size of a published or written file.
const MaxRemoteConfig = 256 << 10

// Metric name suffixes of the remote configuration.
const (
	SuffixConfig         = "/Config"
	SuffixConfigHash     = "/ConfigHash"
	SuffixConfigRevision = "/ConfigRevision"
	SuffixConfigResult   = "/ConfigResult"
)

var (
	// ErrRemoteDisabled means the Edge Node does not accept configuration
	// writes (edge_node.remote_config is not "write").
	ErrRemoteDisabled = errors.New("remote configuration writes are disabled on this Edge Node")
	// ErrUnknownDriver means no driver has that name.
	ErrUnknownDriver = errors.New("unknown driver")
)

// ParseRemoteMode reads the edge_node.remote_config setting.
func ParseRemoteMode(s string) (RemoteMode, error) {
	switch RemoteMode(strings.ToLower(strings.TrimSpace(s))) {
	case "", RemoteOff:
		return RemoteOff, nil
	case RemoteRead:
		return RemoteRead, nil
	case RemoteWrite:
		return RemoteWrite, nil
	}
	return RemoteOff, fmt.Errorf("invalid remote_config %q (off, read or write)", s)
}

// SetRemoteMode selects the remote configuration mode. Call it before Apply.
func (m *Manager) SetRemoteMode(mode RemoteMode) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.remote = mode
}

func readConfig(path string) (content, hash string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	return string(b), hashOf(b)
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func (m *Manager) configMetrics(st *driverState) []ports.MetricPayload {
	prefix := "Drivers/" + st.driver.Name()
	content := st.content
	if len(content) > MaxRemoteConfig {
		content = ""
	}
	str := string(domain.MetricDataTypeString)
	return []ports.MetricPayload{
		{
			Name: prefix + SuffixConfig, DataType: str, Value: content,
			Properties: &ports.MetricProperties{
				Writable:    m.remote == RemoteWrite,
				Description: "Driver configuration file " + filepath.Base(st.path),
			},
		},
		{Name: prefix + SuffixConfigHash, DataType: str, Value: st.hash},
		{Name: prefix + SuffixConfigRevision, DataType: string(domain.MetricDataTypeInt64), Value: st.revision},
		{Name: prefix + SuffixConfigResult, DataType: str, Value: st.result},
	}
}

// HandleNodeCommand applies an NCMD metric addressed to the remote
// configuration ("Drivers/<name>/Config"). handled is false for any other
// metric.
func (m *Manager) HandleNodeCommand(name string, value any) (handled bool, err error) {
	driver, ok := strings.CutPrefix(name, "Drivers/")
	if !ok {
		return false, nil
	}
	driver, ok = strings.CutSuffix(driver, SuffixConfig)
	if !ok || driver == "" {
		return false, nil
	}
	content, isString := value.(string)
	if !isString {
		return true, fmt.Errorf("%s: value must be a String", name)
	}
	return true, m.WriteConfig(driver, content)
}

// WriteConfig replaces the configuration file of a driver after the driver
// accepts it. On rejection the previous file is restored; the outcome is
// published in ConfigResult either way.
func (m *Manager) WriteConfig(driverName, content string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	if m.remote != RemoteWrite {
		return ErrRemoteDisabled
	}

	var owner *driverState
	for _, st := range m.drivers {
		if st.driver.Name() == driverName {
			owner = st
			break
		}
	}
	if owner == nil {
		return fmt.Errorf("%w: %s", ErrUnknownDriver, driverName)
	}
	var targets []*driverState
	for _, st := range m.drivers {
		if st.path == owner.path {
			targets = append(targets, st)
		}
	}

	reject := func(reason string) error {
		for _, st := range targets {
			st.revision++
			st.result = "rejected: " + reason
		}
		_ = m.publishStatusLocked(false)
		return errors.New(reason)
	}
	if len(content) > MaxRemoteConfig {
		return reject(fmt.Sprintf("file too large (%d bytes, limit %d)", len(content), MaxRemoteConfig))
	}
	if strings.TrimSpace(content) == "" {
		return reject("empty configuration")
	}

	previous, err := os.ReadFile(owner.path)
	if err != nil {
		return reject(fmt.Sprintf("read current file: %v", err))
	}
	if err := writeAtomic(owner.path, []byte(content)); err != nil {
		return reject(fmt.Sprintf("write file: %v", err))
	}

	log.Printf("Lifecycle: remote configuration for %s (%d bytes)", owner.path, len(content))
	errs := m.applyLocked(targets, owner.path, content, hashOf([]byte(content)))
	if len(errs) == 0 {
		return m.finishReloadLocked(nil)
	}

	// Rejected: put the previous file back. Drivers that rolled back keep
	// running with it; a degraded driver is reloaded from it.
	if err := writeAtomic(owner.path, previous); err != nil {
		errs = append(errs, fmt.Errorf("restore %s: %w", owner.path, err))
	}
	prevHash := hashOf(previous)
	for _, st := range targets {
		if st.lastError == "" {
			continue // accepted (several drivers share the file)
		}
		result := st.result
		if isDegraded(st) {
			if err := st.driver.ReloadConfig(owner.path); err != nil {
				log.Printf("Lifecycle: driver %s not recovered with its previous file: %v", st.driver.Name(), err)
				continue
			}
		}
		st.lastError = ""
		st.content, st.hash = string(previous), prevHash
		st.result = result
	}
	return m.finishReloadLocked(errs)
}

func isDegraded(st *driverState) bool {
	dg, ok := st.driver.(degradable)
	return ok && dg.Degraded() != nil
}

// writeAtomic replaces path through a temporary file in the same directory,
// keeping the file mode.
func writeAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}
