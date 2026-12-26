package yorkie

import _ "embed"

//go:embed yorkon.ans
var headerArt string

func HeaderArt() string { return headerArt }
