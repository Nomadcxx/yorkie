package yorkie

import _ "embed"

//go:embed yorkie1.ans
var headerArt string

func HeaderArt() string { return headerArt }
