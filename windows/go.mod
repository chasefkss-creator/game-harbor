module gameharbor/windows

go 1.25.0

require gameharbor.local/pack-helper v0.0.0

replace gameharbor.local/pack-helper => ../client

require github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808

require golang.org/x/oauth2 v0.36.0

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect
	golang.org/x/sys v0.0.0-20210218145245-beda7e5e158e // indirect
)
