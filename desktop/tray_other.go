//go:build !darwin && !linux

package main

func (a *App) startTray() {}

func (a *App) refreshTray() {}
