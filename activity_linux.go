//go:build linux

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/screensaver"
	"github.com/jezek/xgb/xproto"
)

func getActiveWindowProcess() (string, string) {
	conn, err := xgb.NewConn()
	if err != nil {
		return "", ""
	}
	defer conn.Close()
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	activeAtom, err := internAtom(conn, "_NET_ACTIVE_WINDOW")
	if err != nil {
		return "", ""
	}
	active, err := xproto.GetProperty(conn, false, root, activeAtom, xproto.AtomWindow, 0, 1).Reply()
	if err != nil || active == nil || len(active.Value) < 4 {
		return "", ""
	}
	window := xproto.Window(binary.NativeEndian.Uint32(active.Value[:4]))
	title := ""
	nameAtom, err := internAtom(conn, "_NET_WM_NAME")
	if err == nil {
		if property, propertyErr := xproto.GetProperty(conn, false, window, nameAtom, 0, 0, 1024).Reply(); propertyErr == nil && property != nil {
			title = string(property.Value)
		}
	}
	pidAtom, err := internAtom(conn, "_NET_WM_PID")
	if err != nil {
		return "", title
	}
	pidProp, err := xproto.GetProperty(conn, false, window, pidAtom, xproto.AtomCardinal, 0, 1).Reply()
	if err != nil || pidProp == nil || len(pidProp.Value) < 4 {
		return "", title
	}
	pid := binary.NativeEndian.Uint32(pidProp.Value[:4])
	path, err := os.Readlink(filepath.Join("/proc", itoa(pid), "exe"))
	if err != nil {
		return "", title
	}
	return filepath.Base(path), title
}

func isUserIdle(threshold time.Duration) bool {
	conn, err := xgb.NewConn()
	if err != nil {
		return false
	}
	defer conn.Close()
	if err := screensaver.Init(conn); err != nil {
		return false
	}
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	info, err := screensaver.QueryInfo(conn, xproto.Drawable(root)).Reply()
	return err == nil && info != nil && time.Duration(info.MsSinceUserInput)*time.Millisecond >= threshold
}

func internAtom(conn *xgb.Conn, name string) (xproto.Atom, error) {
	reply, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	return reply.Atom, nil
}

func itoa(value uint32) string {
	if value == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for value > 0 {
		i--
		buf[i] = byte('0' + value%10)
		value /= 10
	}
	return string(buf[i:])
}
