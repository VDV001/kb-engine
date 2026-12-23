//go:build !windows

package catalogjson

func transientRename(error) bool { return false }
