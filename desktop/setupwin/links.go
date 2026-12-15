package main

import "strings"

type linkState int

const (
	absent linkState = iota
	owned
	foreign
)

func belongsToApp(target, args, exe string) bool {
	return args == "" && strings.EqualFold(target, exe)
}
