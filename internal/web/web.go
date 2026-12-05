package web

import "embed"

// StaticFS holds the embedded web UI assets.
//
//go:embed static/*
var StaticFS embed.FS
