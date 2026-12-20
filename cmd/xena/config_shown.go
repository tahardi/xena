package main

type configShown struct {
	Version int                    `json:"version"`
	Files   map[string]configEntry `json:"files"`
}
