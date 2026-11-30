//go:build linux

package view

import (
	"io/fs"
	"syscall"
)

func stampFromFileInfo(info fs.FileInfo) fileStamp {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return fileStamp{
			dev:   uint64(st.Dev),
			ino:   uint64(st.Ino),
			size:  st.Size,
			mtime: st.Mtim.Nano(),
			ctime: st.Ctim.Nano(),
		}
	}
	return fileStamp{
		size:  info.Size(),
		mtime: info.ModTime().UnixNano(),
	}
}
