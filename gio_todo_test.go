//go:build !headless

package main

func init() { gioWantAreas = append(gioWantAreas, "todo") }
