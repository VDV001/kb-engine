package main

import "strings"

type linkState int

const (
	absent linkState = iota
	owned
	foreign
)

type linkAction int

const (
	createLink linkAction = iota
	moveLink
	keepLink
	retireOldLink
	conflictLink
)

func belongsToApp(target, args, exe string) bool {
	return args == "" && strings.EqualFold(target, exe)
}

func planLink(old, current linkState) linkAction {
	switch {
	case current == foreign:
		return conflictLink
	case current == owned && old == owned:
		return retireOldLink
	case current == owned:
		return keepLink
	case old == owned:
		return moveLink
	default:
		return createLink
	}
}
