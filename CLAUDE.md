# CLAUDE.md

GM-Paintshop restores the station Paintshop CCP cut from the RMR client. Pilots give their ship a
faction livery and recolour it with the client's 15 paints. It is an overlay module and optional:
the server builds and runs without it. Design and rules are in `docs/PAINTSHOP.md`.

## Build

- `mod-rebuild.ps1` maps folders onto server packages with `go build -overlay`:

  | Module folder | Server package |
  |---|---|
  | `db/` | `db` |
  | `esp/` | `esp` |
  | `main/` | `cmd/gurimoon` |
  | `module/` | `modules/paintshop` (the blank-import target) |

  `mod-rebuild.sh` is the POSIX copy. Add any new folder to both scripts.
- The server's `rebuild.bat` picks this folder up. A `.disabled` file here leaves it out.
- `mod-rebuild.ps1 -Test` runs the tests. SQL tests need `GURIMOON_TEST_DSN` pointing at a scratch
  database; they shadow `paintshop_jobs` and `entity` with TEMPORARY tables.
- `main/paintshop_catalog.go` is generated: `python tools/gen_catalog.py`. It reads the client's
  `.stuff` archives and the server's `sql/` dumps. Never edit it by hand.

## Rules

- **File names.** Every file is named `paintshop*`. An overlay file with a core file's name replaces
  that file, and the scripts refuse to build.
- **Core seams only** (`docs/module-seams.md` in the server repo):
  - `moduleBootHooks`
  - `moduleServices["paintshop"]`
  - `destiny.SlimExtraKeys`, chained, never overwritten
  - `character.RegisterModuleClientPatch`
  - the ESP seams

  Never patch a core file. If a hook is missing, add a nil-by-default seam to core.
- **Client patch.** `paintshopPy` (`main/paintshop_clientpy.go`) is a Go raw string, so it must not
  contain a backtick. It is Python 2.3:
  - no `sorted`, `set`, conditional expressions, `with` or decorators;
  - no try/except/finally in one statement;
  - spaces, not tabs;
  - `_gm_paintshop()` ends in `return 1`.

  `TestPaintshopClientPatchWellFormed` checks part of this. Also run `py -2` compile on the
  extracted source after edits.
- **Templates.** `paintshopAdminTmpl` (`esp/paintshop_tmpl.go`) is a Go raw string: no backtick.
- **Table.** Never drop or alter `paintshop_jobs` in a way an older build cannot read. The server
  keeps the table while the module is out, and the paint comes back with the module.
- **The slim key** is computed from the in-memory cache: no DB on that path.
- **Rolebots.** Do not touch Rolebots from here (owner's decision, 2026-12).
