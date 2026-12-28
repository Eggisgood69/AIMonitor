//go:build !windows

package main

import "os"

func openShared(p string) (*os.File, error) { return os.Open(p) }
