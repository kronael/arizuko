package container

// CodexCredMounts are the shared-credential files the mount renderer stages
// into the turn's codex home (auth.json writable, the rest read-only).
var CodexCredMounts = []string{"auth.json", "config.toml"}
