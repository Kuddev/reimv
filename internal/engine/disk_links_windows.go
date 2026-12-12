package engine

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func checkWritableDisk(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 {
		return errors.New("拒绝将共享基线用作可写磁盘")
	}
	return nil
}
