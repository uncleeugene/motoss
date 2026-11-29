//go:build !(darwin || linux || freebsd || openbsd || netbsd || dragonfly || windows)

package main

import "os"

// No portable file locking here: runs are not kept apart.
func tryLock(*os.File) error { return nil }

func unlock(*os.File) {}
