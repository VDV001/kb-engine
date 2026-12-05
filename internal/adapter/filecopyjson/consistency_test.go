package filecopyjson

import (
	"io/fs"
	"testing"
)

func TestReadRecordsObservesResultPublishedAfterFirstLookup(t *testing.T) {
	readResult := 0
	read := func(name string) ([]byte, error) {
		switch name {
		case "id.plan":
			return []byte(`{"state":"pending"}`), nil
		case "id.claim":
			return []byte("confirm"), nil
		case "id.result":
			readResult++
			if readResult == 2 {
				return []byte(`{"state":"completed","confirmed":true}`), nil
			}
		}
		return nil, fs.ErrNotExist
	}
	op, claim, err := readRecords(read, "id")
	if err != nil || op.State != "completed" || claim != "" {
		t.Fatalf("operation %+v, claim %q, error %v", op, claim, err)
	}
}
