//go:build !windows

package main

import (
	"io"
	"os"
)

func enableKeyRecords()  {}
func disableKeyRecords() {}

func programOutput() io.Writer { return os.Stdout }
