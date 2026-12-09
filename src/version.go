package main

// version is the SemVer release number for dev and PR builds; bump it with every change.
// Release CI overrides it from the tag via -ldflags "-X main.version=...", so it must stay a var.
var version = "1.1.2"
