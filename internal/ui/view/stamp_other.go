//go:build !linux

package view

import "io/fs"

func stampFromFileInfo(info fs.FileInfo) fileStamp {
	return fileStamp{
		size:  info.Size(),
		mtime: info.ModTime().UnixNano(),
	}
}
