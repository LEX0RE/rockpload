//go:build !windows

package app

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

func TestApplyUpdateElevatedExplainsPermission(t *testing.T) {
	cause := &fs.PathError{Op: "open", Path: "/opt/rockpload/.rockpload.new", Err: fs.ErrPermission}

	err := applyUpdateElevated(nil, cause)
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("cause lost from %v", err)
	}
	if got := usererr.Explain(err); got.Code != usererr.CodeUpdatePermission {
		t.Errorf("Explain().Code = %q, want %q", got.Code, usererr.CodeUpdatePermission)
	}
}
