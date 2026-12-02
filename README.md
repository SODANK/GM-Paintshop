# GM-Paintshop

An optional GuriMoon module that restores the station **Paintshop** service CCP cut from the RMR
client. At a station with the service, pilots can give their ship a faction livery and recolour its
primary and secondary paint with the client's 15 cut paints. Everyone in space sees the result.

## Install

Drop this folder into the server's `modules\` and rebuild:

```powershell
C:\GuriMoon\rebuild.bat
```

Nothing is installed on the client: the UI is pushed at login like the server's other client
patches.

## Remove

Choose how much to remove:

- **Hide it for now:** set server_settings `paintshop.enabled = 0` (ESP → Paintshop). Ships show
  stock and the service refuses calls. No rebuild is needed.
- **Stop sending the UI:** set server_settings `clientPatches.paintshop = 0`. Pilots who log in
  afterwards get no Paintshop button.
- **Take it out of the build:** add a `.disabled` file to this folder (or delete it) and rebuild.
  The core is stock again.

In every case the `paintshop_jobs` table and the "Paintshop Fee" journal type stay. Paint comes
back when the module does.

## Settings

| server_settings | Default | Meaning |
|---|---|---|
| `paintshop.enabled` | 1 | 0 closes the Paintshop and hides all paint |
| `paintshop.feeLivery` | 500000 | ISK to change the livery |
| `paintshop.feePrimary` | 150000 | ISK to change the primary paint |
| `paintshop.feeSecondary` | 150000 | ISK to change the secondary paint |
| `paintshop.feeEmblem` | 250000 | ISK for a new emblem shape or emblem colour |
| `clientPatches.paintshop` | 1 | 0 stops pushing the client UI |

Only changed slots are charged. Going back to stock is free. The fee goes to the station owner
(journal type 1310, "Paintshop Fee").

## Where

The Paintshop opens at stations whose operation includes the service bit 131072. In the stock data
those are operations 20, 24, 25 and 28 (409 stations). Station services are edited per operation in
ESP.

See `docs/PAINTSHOP.md` for how it works.
