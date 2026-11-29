//go:build windows

package httpapi

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func recoverySecurityDescriptor(inheritance string) (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return windows.SecurityDescriptorFromString("D:P(A;" + inheritance + ";FA;;;" + user.User.Sid.String() + ")(A;" + inheritance + ";FA;;;SY)")
}

func createRecoveryFile(dir string) (*os.File, error) {
	sd, err := recoverySecurityDescriptor("")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ".remedy-recovery-"+rand.Text()+".partial")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	attributes := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ, &attributes, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	runtime.KeepAlive(sd)
	if err != nil {
		return nil, &os.PathError{Op: "create private recovery file", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func publishRecoveryFile(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return &os.PathError{Op: "recover", Path: destination, Err: os.ErrExist}
	}
	return err
}

func createProfileRecoveryDir(dir string) (string, error) {
	sd, err := recoverySecurityDescriptor("OICI")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, ".remedy-profile-"+rand.Text()+".partial")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	attributes := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	err = windows.CreateDirectory(name, &attributes)
	runtime.KeepAlive(sd)
	if err != nil {
		return "", &os.PathError{Op: "create private recovery directory", Path: path, Err: err}
	}
	return path, nil
}

func publishRecoveryDirectory(source, destination string) error {
	return publishRecoveryFile(source, destination)
}
