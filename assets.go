package yorkie

import _ "embed"

//go:embed yorkie.ans
var headerArt string

func HeaderArt() string { return headerArt }
