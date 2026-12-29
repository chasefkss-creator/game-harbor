package social

import _ "embed"

//go:embed panel.html
var Panel string

//go:embed community.js
var communityUI string

//go:embed profile-check.js
var ProfileCheckJS string

//go:embed gale.js
var GaleJS string

var Script = ProfileCheckJS + "\n;" + communityUI
