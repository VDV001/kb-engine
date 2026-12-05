package localfiles

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func publishNew(root *os.Root, name string, _ fs.FileMode, write func(io.Writer) error) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	temp := ".dvk-" + rand.Text() + ".tmp"
	f, err := openPrivateStage(windows.Handle(dir.Fd()), temp)
	if err != nil {
		return &os.PathError{Op: "create", Path: temp, Err: err}
	}
	defer closeStage(f)
	if err := write(f); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := linkHandle(f, dir, name); err != nil {
		return &os.LinkError{Op: "link", Old: temp, New: name, Err: err}
	}
	return nil
}

func openPrivateStage(dir windows.Handle, name string) (*os.File, error) {
	path, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		Length:        uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})),
		RootDirectory: dir,
		ObjectName:    path,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	var h windows.Handle
	// A writer with directory access cannot rename or overwrite the staging
	// file while we own this handle. The final link is made from the handle.
	err = windows.NtCreateFile(&h, windows.GENERIC_WRITE|windows.DELETE|windows.SYNCHRONIZE, &attrs,
		&windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL, 0,
		windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return nil, fileError(err)
	}
	return os.NewFile(uintptr(h), name), nil
}

func linkHandle(source, destination *os.File, name string) error {
	// FILE_LINK_INFORMATION (ntifs.h). Class 11 is the FILE_INFORMATION_CLASS
	// accepted by NtSetInformationFile, not the Win32 class of a similar name.
	const fileLinkInformation = 11
	type linkInformation struct {
		ReplaceIfExists byte
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [260]uint16
	}
	filename, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	info := linkInformation{RootDirectory: windows.Handle(destination.Fd())}
	copy(info.FileName[:], filename)
	info.FileNameLength = uint32(2 * (len(filename) - 1))
	err = windows.NtSetInformationFile(windows.Handle(source.Fd()), &windows.IO_STATUS_BLOCK{},
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), fileLinkInformation)
	return fileError(err)
}

func closeStage(f *os.File) {
	// The handle identifies the staging link. Mark that link for deletion
	// before dropping the handle; the newly published name is independent.
	remove := byte(1)
	_ = windows.NtSetInformationFile(windows.Handle(f.Fd()), &windows.IO_STATUS_BLOCK{},
		&remove, 1, windows.FileDispositionInformation)
	_ = f.Close()
}

func fileError(err error) error {
	if status, ok := errors.AsType[windows.NTStatus](err); ok {
		return status.Errno()
	}
	return err
}
