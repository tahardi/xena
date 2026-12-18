package vm

import "time"

type Phase struct {
	Name string
	Took time.Duration
}
