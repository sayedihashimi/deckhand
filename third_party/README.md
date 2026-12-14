# Patched dependencies

## ultraviolet

`third_party/ultraviolet` is a copy of [charmbracelet/ultraviolet](https://github.com/charmbracelet/ultraviolet) at commit `6b8d4baf91b4c933e6613b0eefc8f180f6eda002` (module version `v0.0.0-20261008173134-6b8d4baf91b4`, the one Bubble Tea v2.1.1 resolves to here), with one fix. `go.mod` points the module at it:

```
replace github.com/charmbracelet/ultraviolet => ./third_party/ultraviolet
```

### What changed, and why

deckhand crashed with `index out of range [0] with length 0` in `eventScanner.encodeGraphemeBufs` (terminal_reader.go:423) when it was in win32-input-mode (#129).

On Windows, `TerminalReader.StreamEvents` runs two goroutines: `streamData` reads console input records and turns them into bytes (`serializeWin32InputRecords`), and `StreamEvents` decodes those bytes (`scanEvents`). Both used the same `eventScanner` grapheme buffers. `scanEvents` collects into them the characters of win32-input-mode records that have no virtual key, and `serializeWin32InputRecords` drained them at the end of every batch of records. The console sends a character the keyboard layout has no key for (é, …, an emoji) as a key-down and a key-up record with no virtual key. If the reader drained the key-up buffer after `encodeGraphemeBufs` checked its length and before it read `d.graphemeBuf[kd][0]`, it panicked. Lots of input batches (moving the mouse) made that likely.

The fix gives the reader goroutine its own buffers: a new `TerminalReader.recordGraphemes eventScanner` field, used by `serializeWin32InputRecords` in place of `d.eventScanner`. The diff is that field (terminal_reader.go) and three changed lines (terminal_reader_windows.go). `terminal_reader_race_windows_test.go` is new: one test checks that serializing records leaves the scanner's buffers alone, and one runs the two goroutines over mouse reports and key-up records and fails on the panic. Both fail without the fix.

### What's in the copy

Only what deckhand's build needs. `go list -deps ./...` from the repo root (for Windows and Linux) shows that deckhand uses two packages of the module: `github.com/charmbracelet/ultraviolet` and `.../ultraviolet/screen`.

Kept:

- `LICENSE` (MIT; it must stay with the code), `go.mod` and `go.sum`, unchanged.
- Every non-test `.go` file in the module root (all platforms, so `GOOS=linux go build ./...` keeps working) and in `screen/`, unchanged apart from the patch.
- Tests for the patched code: `terminal_reader_race_windows_test.go` (new, the two tests above), `key_test.go` (upstream; parses sequences and reads input through `TerminalReader`, including split reads) and `decoder_test.go` (upstream; the decoder, including the win32-input-mode helpers).

Removed: `.github/`, `.golangci.yml`, `.goreleaser.yml`, `.gitattributes`, `README.md`, `TUTORIAL.md`, the packages deckhand doesn't import (`layout/`, `internal/casso`, `internal/lru`), and every other upstream `_test.go` file (in the root and `screen/`). Upstream's copy had no `examples/` or `testdata/`.

So `git diff --no-index` against the module cache shows the patch, the new test file, and the removed files.

### Testing it

The copy is its own module, so `go test ./...` from the repo root doesn't run its tests. CI runs the kept tests with:

```powershell
go -C third_party/ultraviolet vet ./...
go -C third_party/ultraviolet test ./...
```

### Dropping it

When upstream ultraviolet has a fix and Bubble Tea (or deckhand's `go.mod`) uses a version with it:

1. Delete the `replace` line from `go.mod` and the `third_party/ultraviolet` folder (and this section).
2. `go get github.com/charmbracelet/ultraviolet@<fixed version>` if Bubble Tea doesn't pull it in, then `go mod tidy`.
3. Remove the "Patched ultraviolet" step from `.github/workflows/build.yml` and the notes in CLAUDE.md and README.md (Crashes, and the `go install` note in Getting started).
4. Run the tests: `TestE2EWin32MouseFlood` covers the crash through ConPTY.

### Refreshing it from upstream

To move the copy to a newer upstream commit (while upstream still lacks the fix):

1. `go get github.com/charmbracelet/ultraviolet@<commit>` in a scratch module, or find the version in the module cache (`go env GOMODCACHE`).
2. Replace the kept files with the new version's: `LICENSE`, `go.mod`, `go.sum`, the root's non-test `.go` files, `screen/`'s non-test `.go` files, `key_test.go` and `decoder_test.go`. Add any new non-test files in those two packages, and check `go list -deps ./...` for packages deckhand newly needs.
3. Reapply the patch: add the `recordGraphemes eventScanner` field to `TerminalReader` in `terminal_reader.go`, and in `terminal_reader_windows.go` change the three `d.eventScanner.` calls in `serializeWin32InputRecords` to `d.recordGraphemes.`.
4. Keep `terminal_reader_race_windows_test.go`, update the commit and version at the top of this file, and run the checks in CLAUDE.md, including `TestE2EWin32MouseFlood`.
