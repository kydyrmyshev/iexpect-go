//go:build !unix

package runner

import "os/exec"

// На не-unix системах убивается только сам процесс (поведение по умолчанию).
func killProcessGroup(*exec.Cmd) {}
