// Package paintshop is the GM-Paintshop module's import target.
//
// It holds no code. The Paintshop lives in files the overlay ADDS to the core's
// db, esp and main packages (mod-rebuild.ps1), which register themselves from
// init(). This package exists because the module contract enables a module by
// blank-importing a package under gurimoon/modules/.
package paintshop
