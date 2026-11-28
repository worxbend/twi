// Package debuglog writes opt-in JSON-line diagnostics with explicit redaction.
//
// Callers provide curated fields instead of raw structs. This keeps transport,
// auth, config, storage, and render diagnostics useful without exposing
// OAuth tokens, refresh tokens, client secrets, callback values, or private
// source URLs.
//
// Open and OpenFile own the log file: they refuse a symlink at the final
// path, anything but a regular file, and a file group or other may access,
// before anything is written.
package debuglog
