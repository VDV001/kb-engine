package main

import (
	"errors"
	"strings"
)

type linkState int

const (
	absent linkState = iota
	owned
	foreign
)

func belongsToApp(target, args, exe string) bool {
	return args == "" && strings.EqualFold(target, exe)
}

// Only migrate a shortcut whose target and arguments belong to this installation.
func shortcutPlan(old, current linkState) (create, rename bool, err error) {
	switch current {
	case owned:
		return false, false, nil
	case absent:
		return old != owned, old == owned, nil
	default:
		return false, false, errors.New("имя DVK Desktop в «Пуск» занято другим ярлыком")
	}
}
