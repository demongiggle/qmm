# Server architecture

One daemon owns a session. Its event loop in `internal/server/server.go`
serializes changes to windows, focus, settings and attached clients. Each pane
has a PTY reader. Each attachment has a `clientView` for its menus, selection,
drag preview and previous frame, plus a writer for its outgoing queue.

The paths below are relative to `internal/server` unless otherwise indicated.

| Flow | Entry points and state owners | Representative tests |
| --- | --- | --- |
| Attach and disconnect | `cmd/qmm/main.go` selects the session. `client.AttachWithSwitch` in `internal/client/client.go` starts the handshake. In `connection.go`, the accept loop tracks pending handshakes and `registerClient` adds established clients to the event loop. The writer sends `Welcome` before starting the reader. Detach and shutdown drain final controls with a write deadline before closing the socket. | `integration_test.go` · `TestServerLifecycle` |
| Session restart | `internal/protocol/restart.go` defines `CapRestart`, `RestartRequest`, `Restarting`, and `FeatureRestart`. `connection.go` completes control-only `Hello.Control` handshakes without registering clients or consuming startup warnings. `restart.go` owns capture, validation, atomic one-shot `<socket>.restart.toml` snapshots, startup restore, and the `Ctrl-a R` confirmation path; `server.go` arms `prepareRestart` and runs `teardownRestart`. `cmd/qmm/main.go` implements `qmm restart` and relaunches/reattaches; `internal/client/client.go` returns `SwitchRequest{Restart: true}` on `Restarting`. | `restart_test.go` · `TestInAppRestartRestoresSessionState` |
| Keys, pointer actions and menus | The client normalizes terminal keys into structured `protocol.KeyEvent` messages when `CapKeyEvent` is negotiated (falling back to `protocol.Input` for legacy servers). `handleClientMessage` in `actions.go` receives the decoded message. `overlays.go` defines the per-client overlay transitions and shared order for input and rendering. `menuView` in `client_view.go` owns full-screen menu state. `internal/termkeys` is the single encoder from `KeyEvent` to the active pane's negotiated VT mode (legacy, `DECCKM`, xterm `modifyOtherKeys`, Kitty CSI-u). Add bindings to `prefixBindings` in `actions.go` and put menu-specific actions in the feature file. | `interaction_behavior_test.go` · `TestOverlayRoutesMouseAndKeyboardPerClient`. `actions_test.go` · `TestKeyEventForwardingAndInterception` |
| Window tab reorder | The client arms a tab press in `handleMouse` in `internal/client/render.go`; `WindowDragStart/Update/End/Cancel` messages reach `windowDrag*` in `window_move.go`. `windowList` in `windows.go` owns ordered windows and active/last focus. Reorder assigns dense display numbers without changing window IDs. `drawStatusBar` in `compose.go` paints the initiating client's insertion marker from its `clientView.windowDrag`. | `window_move_test.go` · `TestWindowDragReordersDenselyAndPreservesIdentity`, `TestWindowDragMarkerIsClientLocal` |
| Divider drag, pane move, zoom and resize | `dragUpdate` in `drag.go` edits a clone for the initiating client and `dragEnd` installs it. `move_pane.go` owns per-client target-window previews for `prefix+m` and right-drag to tab (`ActionMovePanePreview`/`Commit`/`Cancel`), committing with aspect-ratio auto-splitting and empty-window cleanup. In `pane_geometry.go`, `frameGeometry` selects the tree to draw, `paneRects` supplies committed hit and copy targets, and `relayout` sizes the terminals. | `drag_test.go` · `TestSplitterDragCommitsPTYSizeOnRelease`. `move_pane_test.go` · `TestPrefixMoveModeCyclesPreviewsAndCommits`. `geometry_behavior_test.go` · `TestNestedZoomUsesSmallestClientDimensionsAndRestoresSplit` |
| Drop-down panel | `dropdown.go` owns the session's global drop-down pane (`session.dropdown`), top-drawer geometry (`dropdownRects`), toggle/hide lifecycle (`toggleDropdown`, `hideDropdown`), modal prefix/pointer gating (`dropdownAllowedBinding`, `dropdownFocusTarget`, `dropdownConsumesAction`), and 3-sided overlay rendering (`drawDropdown`, preserving clickable status-bar tabs). Window switching (`selectWindow`, `cycleWindow`, `lastWindow` in `actions.go`) and pane switching (`cyclePane`, `focusAt` in `actions.go`) fold the panel while keeping its shell alive. `focusedPane` in `session.go` and `paneRects`/`windowPaneRects` in `pane_geometry.go` route typing, paste, copy mode, and mouse selection to the panel while open; `handlePaneExit` in `server.go` keeps its exit independent of session shutdown. | `dropdown_test.go` · `TestDropdownPersistsAcrossWindowsAndIgnoresShutdown`, `TestDropdownModalFocusIsolation`, `TestDropdownWindowSwitchHidesPanel`, `TestDropdownPaneSwitchHidesPanel`, `TestDropdownMouseClickPaneFoldsAndFocuses` |
| Host and internal paste | `pasteBuffer` in `internal/client/paste.go` collects tcell bracketed-paste events, normalizing CRLF/LF (including win32-input-mode `VK_RETURN`+Ctrl LF) to CR, and sends `protocol.Paste` (`CapPaste`, legacy `Input` fallback). `handlePaste` in `interaction.go` swallows pastes while a modal overlay owns the keyboard. `writePanePaste`, `normalizePasteNewlines`, and `sanitizeBracketedPaste` in `actions.go` normalize again, wrap in DEC mode 2004 markers when the focused pane's VT requested them (focused pane follows the drop-down panel while open), strip embedded markers, and drop pastes into frozen windows; `Ctrl-a ]`/`=` pastes take the same path. | `internal/client/paste_test.go` · `TestBracketedPasteNormalizesLineEndings`, `TestBracketedPasteEndToEndThroughTcell`. `paste_test.go` · `TestServerPasteNormalizesNewlinesAndRespectsBracketedPasteMode`, `TestInternalPasteBuffersWrapWhenPaneEnablesBracketedPaste` |
| PTY output, history and copy | `pane.readLoop` and `copyBufferAtCursor` in `pane_output.go` feed the PTY into the VT and snapshot the copy buffer, respectively. `State.scrollUp` in `internal/vt10x/state.go` passes outgoing rows, as `HistoryRow` glyphs tagged with soft-wrap state, to `scrollback.AppendRow` in `scrollback.go`. On width change, `reflowMainScreen` in `internal/vt10x/reflow.go` rewraps history and the main screen together (`scrollback.Replace`, cursor anchors); the alternate screen uses crop/pad `resizeFixed`. Wide runes are lead+dummy cell pairs. `projectVTRow` in `terminal_cells.go` supplies terminal-column cells to both frames and copy snapshots. | `terminal_behavior_test.go` · `TestPaneHistoryFirstScrollAfterShrink`, `TestPaneHistoryBoldColorAcrossReads`. `internal/vt10x/reflow_test.go` · `TestReflowHorizontalShrinkAndGrowRoundTrip`, `TestReflowWideCharactersNoSpuriousSpaces` |
| Keyboard copy and mouse selection | `copy_mode.go` owns keyboard motions and search. `mouse_selection.go` owns live-pane drags and cancellation. Both call `pointSelected` and `selectionText` in `selection.go` for inclusive bounds and clipboard text. `blitSnapshotLine` in `compose.go` draws the highlighted cells. | `selection_test.go` · `TestReverseSelectionAcrossWideCharacter`. `copy_mode_test.go` · `TestCopyModeLinewiseAndRectSelection`. `mouse_select_test.go` · `TestConfiguredCopyKeyCopiesAndClosesSelection` |
| Frame delivery | `broadcast` in `server.go` composes each client's view. `clientView.compose` in `compose.go` diffs against that client's previous grid. `enqueueFrame` in `server.go` coalesces pending deltas. `attach.applyFrame` in `internal/client/render.go` updates the local terminal. | `connection_test.go` · `TestConnectionSlowClientKeepsDeltasAndDoesNotBlockPeer` |
| Settings and saved layouts | Add each option and its TOML key to `settingsSections` in `settings.go`. `settings_toml.go` uses that catalog for both save and load. `persistence.go` serializes runtime config and layout I/O on a worker. The event loop applies each result before preparing the next operation. `config.go` owns atomic writes and invalid-file recovery. `restoreLayout` in `layouts.go` creates a window from a saved tree. The settings and layouts menus hold each client's cursor and editing state. | `config_test.go` · `TestSettingsConfigFixture`. `persistence_behavior_test.go` · `TestExistingConfigControlsRenderedAndInteractiveBehavior`, `TestSavedLayoutV1RestoresThroughMenu` |

## Attach protocol

The client advertises its protocol version and optional capability bits in
`Hello`. The server replies in `Welcome` with the selected version and shared
capabilities. A missing version selects the original gob protocol in either
direction. An incompatible nonzero version is reported during attach using
the existing `Welcome` message type so the client can display the error.

Add actions to the registry in `internal/protocol/actions.go`. The registry
owns the gob type, normalization and dispatch. Assign an unused capability bit
to optional messages introduced after the legacy baseline. The codec requires
that bit on send and receive. A sender can inspect the negotiated capabilities
before selecting an optional operation.

## Where history comes from

The VT parses PTY output and owns the live screen and cursor. When a
main-screen scroll region starts at row zero, the VT passes the outgoing
rows to the pane before moving or clearing any cells. Deleting lines,
scrolling inside a region below row zero, and scrolling the alternate screen
leave history intact. CSI 3 J on the main screen clears history.

Each pane keeps the latest 2,000 outgoing rows in a ring, stored as glyph
slices with a soft-wrap flag per row. It uses the same cell projection as
live frames to preserve colors, styles and wide-character columns (wide
runes are a lead cell plus a dummy cell). Copy mode snapshots history, the
live screen and the cursor under the VT lock. Its saved rows remain valid
when later output advances the ring.

A width change reflows the main screen and its history together: wrapped
logical lines are joined and rewrapped at the new width, styles, hyperlinks,
tab stops, wide pairs, and cursor anchors survive, and shrink-then-grow
round-trips restore the original wrapping. The 2,000-row cap applies to the
reflowed rows. The alternate screen never enters history and does not
reflow; it is cropped or padded in place.
