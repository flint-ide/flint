//go:build !unix

package vscodeimport

import "errors"

func mkfifo(string) error { return errors.New("no FIFOs on this system") }
