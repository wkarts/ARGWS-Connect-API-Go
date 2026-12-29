package main

import (
	"strings"
	"testing"
)

func TestServiceConfig(t *testing.T) {
	good := `{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","LISTEN_ADDR":"127.0.0.1:8080","AUTO_CONNECT":"false"}`
	if _, e := decodeServiceConfig(strings.NewReader(good)); e != nil {
		t.Fatal(e)
	}
	for _, input := range []string{
		`{"AUTHENTICATION_API_KEY":"short"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","PATH":"unsafe"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","DATABASE_PROVIDER":"postgresql"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","DATA_DIR":"relative"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","LISTEN_ADDR":":0"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","LISTEN_ADDR":":70000"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","AUTO_CONNECT":false}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","AUTO_CONNECT":"false","AUTO_CONNECT":"true"}`,
		good + "{}",
	} {
		if _, e := decodeServiceConfig(strings.NewReader(input)); e == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
