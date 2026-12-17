// Package replay materializes the repository state after any step of a session by replaying its file operations on top of a base git tree in temporary directories, and detects untracked ("drift") changes. OZ-004.
package replay
