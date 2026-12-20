package main

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/go-keyring/keyring"
)

func TestCredentialStore_REQ_003(t *testing.T) {
	var saved []byte
	store := credentialStore{
		get: func() ([]byte, error) {
			if saved == nil {
				return nil, keyring.ErrNotFound
			}
			return bytes.Clone(saved), nil
		},
		set: func(data []byte) error { saved = bytes.Clone(data); return nil },
		remove: func() error {
			if saved == nil {
				return keyring.ErrNotFound
			}
			saved = nil
			return nil
		},
	}
	want := credentials{BaseURL: "https://example.invalid", APIKey: fixtureKey}
	if _, err := store.load(); err == nil {
		t.Error("missing credentials accepted")
	}
	if err := store.save(want); err != nil {
		t.Fatal(err)
	}
	if got, err := store.load(); err != nil || got != want {
		t.Error("credential round trip failed")
	}
	for range 2 {
		if err := store.logout(); err != nil {
			t.Error("logout must be idempotent")
		}
	}
	for _, data := range []string{"{", "{}", "{\"api_key\":\"abc\",\"base_url\":\"http://example.invalid\"}"} {
		saved = []byte(data)
		if _, err := store.load(); err == nil {
			t.Error("invalid keyring entry accepted")
		}
	}
	failure := errors.New(fixtureKey)
	store.get = func() ([]byte, error) { return nil, failure }
	store.set = func([]byte) error { return failure }
	store.remove = func() error { return failure }
	_, readErr := store.load()
	for _, err := range []error{readErr, store.save(want), store.logout()} {
		if err == nil || bytes.Contains([]byte(err.Error()), []byte(fixtureKey)) {
			t.Error("unsafe or missing keyring diagnostic")
		}
	}
}

func TestLoginInput_REQ_003(t *testing.T) {
	for _, answers := range [][]string{nil, {""}, {"", " "}, {"http://example.invalid", fixtureKey}, {"", fixtureKey}} {
		i := 0
		got, err := readLoginFields(func(string) (string, error) {
			if i == len(answers) {
				return "", io.EOF
			}
			i++
			return answers[i-1], nil
		})
		if len(answers) == 2 && answers[0] == "" && answers[1] == fixtureKey {
			if err != nil || got.BaseURL != defaultBaseURL || got.APIKey != fixtureKey {
				t.Error("default login failed")
			}
		} else if err == nil || got != (credentials{}) {
			t.Error("interrupted or invalid login accepted")
		}
	}
}
