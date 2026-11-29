//go:build !unix

package acpdriver

import "errors"

func mkfifo(string) error { return errors.New("no FIFOs on this system") }
