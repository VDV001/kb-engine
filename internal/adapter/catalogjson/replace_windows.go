package catalogjson

import (
	"errors"

	"golang.org/x/sys/windows"
)

// A reader without FILE_SHARE_DELETE can briefly prevent replacement.
func transientRename(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
