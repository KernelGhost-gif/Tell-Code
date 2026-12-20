package tell

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SandboxPolicy defines opt-in capability limits for interpreter execution.
// When Enabled is true, filesystem reads/writes and foreign language bridges
// are denied unless explicitly permitted. Timeout applies whenever it is > 0.
type SandboxPolicy struct {
	Enabled     bool
	AllowRead   []string
	AllowWrite  []string
	AllowPython bool
	AllowJS     bool
	Timeout     time.Duration
}

// Validate checks that the policy values are well-formed.
func (p SandboxPolicy) Validate() error {
	if p.Timeout < 0 {
		return fmt.Errorf("sandbox timeout must not be negative")
	}
	for _, entry := range p.AllowRead {
		if strings.ContainsRune(entry, 0) {
			return fmt.Errorf("invalid allow-read path %q", entry)
		}
	}
	for _, entry := range p.AllowWrite {
		if strings.ContainsRune(entry, 0) {
			return fmt.Errorf("invalid allow-write path %q", entry)
		}
	}
	return nil
}

// SetSandbox configures capability limits and optional wall-clock timeout for
// subsequent Exec calls on this session.
func (s *Session) SetSandbox(policy SandboxPolicy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	cloned := SandboxPolicy{
		Enabled:     policy.Enabled,
		AllowRead:   append([]string(nil), policy.AllowRead...),
		AllowWrite:  append([]string(nil), policy.AllowWrite...),
		AllowPython: policy.AllowPython,
		AllowJS:     policy.AllowJS,
		Timeout:     policy.Timeout,
	}
	s.runtime.sandbox = &cloned
	if cloned.Timeout > 0 {
		s.runtime.deadline = time.Now().Add(cloned.Timeout)
	} else {
		s.runtime.deadline = time.Time{}
	}
	return nil
}

func (r *runtime) resetDeadline() {
	if r.sandbox != nil && r.sandbox.Timeout > 0 {
		r.deadline = time.Now().Add(r.sandbox.Timeout)
	} else {
		r.deadline = time.Time{}
	}
}

func (r *runtime) checkDeadline() error {
	if !r.deadline.IsZero() && time.Now().After(r.deadline) {
		timeout := time.Duration(0)
		if r.sandbox != nil {
			timeout = r.sandbox.Timeout
		}
		return &Error{Kind: "TimeoutError", Message: fmt.Sprintf("execution timed out after %s", timeout)}
	}
	return nil
}

func (r *runtime) checkFileRead(path string) error {
	if r.sandbox == nil || !r.sandbox.Enabled {
		return nil
	}
	if sandboxPathAllowed(path, r.sandbox.AllowRead) {
		return nil
	}
	return &Error{
		Kind:    "PermissionError",
		Message: fmt.Sprintf("sandbox denied reading file %q (pass --allow-read to permit it)", path),
	}
}

func (r *runtime) checkFileWrite(path string) error {
	if r.sandbox == nil || !r.sandbox.Enabled {
		return nil
	}
	if sandboxPathAllowed(path, r.sandbox.AllowWrite) {
		return nil
	}
	return &Error{
		Kind:    "PermissionError",
		Message: fmt.Sprintf("sandbox denied writing file %q (pass --allow-write to permit it)", path),
	}
}

func (r *runtime) checkPythonAllowed() error {
	if r.sandbox == nil || !r.sandbox.Enabled || r.sandbox.AllowPython {
		return nil
	}
	return &Error{
		Kind:    "PermissionError",
		Message: "sandbox denied Python bridge access (pass --allow-python or --allow-foreign to permit it)",
	}
}

func (r *runtime) checkJSAllowed() error {
	if r.sandbox == nil || !r.sandbox.Enabled || r.sandbox.AllowJS {
		return nil
	}
	return &Error{
		Kind:    "PermissionError",
		Message: "sandbox denied JavaScript bridge access (pass --allow-js or --allow-foreign to permit it)",
	}
}

func (r *runtime) checkForeignCall(callee any) error {
	switch callee.(type) {
	case pythonFunction:
		return r.checkPythonAllowed()
	case javascriptFunction:
		return r.checkJSAllowed()
	default:
		return nil
	}
}

func sandboxPathAllowed(target string, allowed []string) bool {
	if len(allowed) == 0 || strings.TrimSpace(target) == "" {
		return false
	}
	canonicalTarget, err := canonicalSandboxPath(target)
	if err != nil {
		return false
	}
	for _, entry := range allowed {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		canonicalRoot, err := canonicalSandboxPath(entry)
		if err != nil {
			continue
		}
		if pathWithinRoot(canonicalTarget, canonicalRoot) {
			return true
		}
	}
	return false
}

func canonicalSandboxPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Resolve the nearest existing ancestor so new files created inside a
	// symlinked directory (for example /var/tmp -> /private/var/tmp) match.
	var tail []string
	current := abs
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return abs, nil
		}
		tail = append([]string{filepath.Base(current)}, tail...)
		current = parent
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func pathWithinRoot(target, root string) bool {
	if os.PathSeparator == '\\' {
		target = strings.ToLower(target)
		root = strings.ToLower(root)
	}
	if target == root {
		return true
	}
	sep := string(os.PathSeparator)
	prefix := root
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(target, prefix)
}
