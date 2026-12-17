package main

import (
	"errors"
	"fmt"
	"time"
)

type windowState struct {
	ready, exited bool
	code          uint32
}

func awaitWindow(timeout time.Duration, probe func() (windowState, error)) error {
	deadline := time.Now().Add(timeout)
	for {
		state, err := probe()
		switch {
		case err != nil:
			return errors.New("OnDomReady: ошибка проверки процесса")
		case state.exited:
			return fmt.Errorf("%s завершился до подтверждения OnDomReady (код %d)", launcher, state.code)
		case state.ready:
			return nil
		case time.Until(deadline) <= 0:
			return fmt.Errorf("OnDomReady: таймаут %s", timeout)
		}
		time.Sleep(min(50*time.Millisecond, time.Until(deadline)))
	}
}
