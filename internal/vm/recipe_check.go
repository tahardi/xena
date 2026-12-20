package vm

type RecipeCheck struct {
	Detail           string
	Recorded         bool
	DotclaudeChecked bool
	Changes          []Change
}
