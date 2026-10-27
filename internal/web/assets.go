package web

import "embed"

//go:embed templates/*.html static/* static/vendor/*
var assets embed.FS
