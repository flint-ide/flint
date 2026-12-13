//go:build !linux

package main

// No synthetic OS input outside Linux/X11 (XTest): the benchmark modes that
// need it (xtype, xscroll, ime) report a note and stop. The in-process modes
// (type, cursors, scroll, flow, open) and the interactive "imetest" screen work
// everywhere.

import (
	"errors"
	"time"
)

type xInput struct{}

func openXInput() (*xInput, error) {
	return nil, errors.New("real OS input injection (XTest) is Linux/X11 only")
}

func (x *xInput) Key(string) time.Time { return time.Now() }
func (x *xInput) KeyDown(string)       {}
func (x *xInput) KeyUp(string)         {}
func (x *xInput) Button(int) time.Time { return time.Now() }
func (x *xInput) Move(int, int)        {}
func (x *xInput) Close()               {}
