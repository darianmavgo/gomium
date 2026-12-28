//go:build windows

package store

import "golang.org/x/sys/windows"

func diskSpace(dir string) (total, free int64, err error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	var mine, all, unused uint64
	if err := windows.GetDiskFreeSpaceEx(p, &mine, &all, &unused); err != nil {
		return 0, 0, err
	}
	return int64(all), int64(mine), nil
}
