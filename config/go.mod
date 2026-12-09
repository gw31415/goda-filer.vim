module goda-filer-config

go 1.26.0

require (
	github.com/Shougo/goda.vim v0.17.0
	github.com/gw31415/goda-filer.vim v0.0.0-00010101000000-000000000000
)

require golang.org/x/sys v0.50.0 // indirect

// This configuration is built from the plugin's own directory. A copy of
// it elsewhere removes this line and gets the module (:help
// goda-filer-config).
replace github.com/gw31415/goda-filer.vim => ../
