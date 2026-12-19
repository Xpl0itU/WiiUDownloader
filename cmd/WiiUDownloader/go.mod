module github.com/Xpl0itU/WiiUDownloader/cmd/WiiUDownloader

go 1.27.0

require (
	github.com/Xpl0itU/WiiUDownloader v0.0.0-00010101000000-000000000000
	github.com/diamondburned/gotk4-adwaita/pkg v0.0.0-20261031204147-41c057c79b39
	github.com/diamondburned/gotk4/pkg v0.4.2-0.20261031093702-169e0f82bca8
	github.com/lithammer/fuzzysearch v1.1.10
)

require (
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/Xpl0itU/WiiUDownloader => ../..
