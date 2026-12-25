//go:build !linux

package daemon

func hideMemory() {} // Mac: the signed app's hardened runtime does this
