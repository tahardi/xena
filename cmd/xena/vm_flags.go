package main

func vmFlags(args []string) ([]string, bool, bool) {
	rest := make([]string, 0, len(args))
	var yes, asJSON bool

	for _, arg := range args {
		switch arg {
		case "--yes":
			yes = true
		case "--json":
			asJSON = true
		default:
			rest = append(rest, arg)
		}
	}

	return rest, yes, asJSON
}
