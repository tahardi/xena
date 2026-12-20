package main

import "encoding/json"

type configEntry struct {
	Path     string          `json:"path"`
	Exists   bool            `json:"exists"`
	Settings json.RawMessage `json:"settings,omitempty"`
	Error    string          `json:"error,omitempty"`
}
