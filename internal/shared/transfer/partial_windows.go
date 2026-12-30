package transfer

import (
	"os"

	"golang.org/x/sys/windows"
)

func checkPartialLinks(f *os.File, _ os.FileInfo) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 {
		return errUnsafePartial
	}
	return nil
}
