//go:build gio && !headless

package main

func init() { gioWantAreas = append(gioWantAreas, "preview") }
