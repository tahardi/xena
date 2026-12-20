package main

type configSaved struct {
	Version         int    `json:"version"`
	Saved           string `json:"saved"`
	Backup          string `json:"backup"`
	TokendRestarted bool   `json:"tokend_restarted"`
}
