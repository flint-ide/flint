//go:build !linux && !darwin && !windows

package main

func rss() (cur, peak float64) { return 0, 0 }
