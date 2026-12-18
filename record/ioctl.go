package main

import (
	"syscall"
	"unsafe"
)

func ioctl(fd uintptr, requete uintptr, valeur *[2]uint32) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, requete, uintptr(unsafe.Pointer(valeur))); e != 0 {
		return e
	}
	return nil
}
