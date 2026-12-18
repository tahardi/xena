package vm

type stopError struct {
	err error
}

func (e stopError) Error() string {
	return e.err.Error()
}

func (e stopError) Unwrap() error {
	return e.err
}
