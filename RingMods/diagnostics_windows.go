package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func diagnosticArgs(mods []Mod, out string) []string {
	args := []string{"-session", "-wait", "3m", "-out", out}
	for _, m := range mods {
		if !m.Enabled || m.Kind != "natives" {
			continue
		}
		logs := filepath.Join(filepath.Dir(m.Path), "logs")
		switch strings.ToLower(filepath.Base(m.Path)) {
		case "erdgametools.dll":
			args = append(args, "-erd-log", filepath.Join(logs, "erdGameTools.log"))
		case "mapforgoblins.dll":
			args = append(args, "-map-logs", logs)
		}
	}
	return args
}

func (a *App) recordSession(mods []Mod) error {
	self, e := os.Executable()
	if e != nil {
		return e
	}
	dir := filepath.Join(a.home, "Stutter")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	log, e := os.CreateTemp(dir, time.Now().Format("20060102-150405-")+"*.log")
	if e != nil {
		return e
	}
	defer log.Close()
	for _, m := range mods {
		if m.Enabled {
			if _, e = fmt.Fprintln(log, "启用：", filepath.Base(m.Path)); e != nil {
				return e
			}
		}
	}
	out := strings.TrimSuffix(log.Name(), ".log") + ".json"
	cmd := exec.Command(filepath.Join(filepath.Dir(self), "GameStutterAnalyzer.exe"), diagnosticArgs(mods, out)...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if e = cmd.Start(); e != nil {
		fmt.Fprintln(log, e)
		return e
	}
	return cmd.Process.Release()
}
