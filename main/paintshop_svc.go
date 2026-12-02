package main

// The "paintshop" RPC service (moduleServices). The client patch calls it as
// sm.RemoteSvc('paintshop').<Method>(...):
//
//   GetOptions(shipID)                          -> dict: what this ship can wear here, the fees,
//                                                  its current paint
//   GetPaint([itemID, ...])                     -> {itemID: (liveryURL or None, primaryID, secondaryID,
//                                                  ((shapeURL, colorID), ...))} for the painted ones
//                                                  (hangar preview)
//   Apply(shipID, liveryKey, primaryID, secondaryID, shape1, color1, shape2, color2, shape3, color3)
//                                               -> dict: charged, balance, current, paint
//   ClientNote(text)                            -> None; logs a client patch diagnostic
//   Reset(shipID)                               -> Apply to stock, free
//   ClientError(text)                           -> None; logs a client patch traceback
//
// Apply and Reset need the pilot docked at a station with the Paintshop service, in a station
// holding the assembled ship they own.

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	evedb "gurimoon/db"
	"gurimoon/marshal"
	"gurimoon/server"
)

// paintshopApplyMu serialises Apply: two calls for one ship must not both charge against the
// same old row.
var paintshopApplyMu sync.Mutex

// paintshopGroupCapsule is const.groupCapsule.
const paintshopGroupCapsule = 29

// errPaintshop is a refusal shown to the pilot as is.
type errPaintshop string

func (e errPaintshop) Error() string { return string(e) }

func handlePaintshopCall(cc *callCtx) error {
	args := cc.cs.ArgTuple.Items
	arg := func(i int) marshal.PyRep {
		if i < len(args) {
			return args[i]
		}
		return marshal.PyNone{}
	}
	switch cc.cs.Method {
	case "GetOptions":
		return paintshopGetOptions(cc, argInt64(arg(0)))
	case "GetPaint":
		return paintshopGetPaint(cc, arg(0))
	case "Apply":
		key, _ := pyStr(arg(1))
		want := evedb.PaintshopJob{LiveryKey: key, PrimaryID: argInt64(arg(2)), SecondaryID: argInt64(arg(3))}
		for i := 0; i < evedb.PaintshopEmblemLayers; i++ {
			want.EmblemShape[i] = argInt64(arg(4 + 2*i))
			want.EmblemColor[i] = argInt64(arg(5 + 2*i))
		}
		return paintshopApply(cc, argInt64(arg(0)), want)
	case "Reset":
		return paintshopApply(cc, argInt64(arg(0)), evedb.PaintshopJob{})
	case "ClientError":
		// The client patch's tracebacks: its own log reaches only a running logserver.exe.
		text, _ := pyStr(arg(0))
		if len(text) > 4000 {
			text = text[len(text)-4000:]
		}
		log.Printf("[%s] paintshop client error char=%d:\n%s", cc.addr, cc.charID, text)
		return server.SendCallRsp(cc.c, cc.pkt, cc.accountID, marshal.PyNone{})
	case "ClientNote":
		// What the client patch found on a hull (model tree, emblem spots), for diagnosis.
		text, _ := pyStr(arg(0))
		if len(text) > 12000 {
			text = text[:12000]
		}
		log.Printf("[%s] paintshop client note char=%d:\n%s", cc.addr, cc.charID, text)
		return server.SendCallRsp(cc.c, cc.pkt, cc.accountID, marshal.PyNone{})
	}
	server.RecordUnhandled(cc.addr, "paintshop", cc.cs, false)
	return server.SendCallException(cc.c, cc.pkt, cc.accountID, nil)
}

func paintshopDict(kv ...any) marshal.PyDict {
	d := marshal.PyDict{}
	for i := 0; i+1 < len(kv); i += 2 {
		d.Items = append(d.Items, marshal.DictEntry{Key: marshal.PyString{Value: kv[i].(string)}, Value: kv[i+1].(marshal.PyRep)})
	}
	return d
}

func paintshopCurrentRep(j evedb.PaintshopJob) marshal.PyRep {
	return marshal.PyTuple{Items: []marshal.PyRep{
		marshal.PyString{Value: j.LiveryKey},
		marshal.PyInt{Value: uint64(j.PrimaryID)},
		marshal.PyInt{Value: uint64(j.SecondaryID)},
		marshal.PyInt{Value: uint64(j.EmblemShape[0])},
		marshal.PyInt{Value: uint64(j.EmblemColor[0])},
		marshal.PyInt{Value: uint64(j.EmblemShape[1])},
		marshal.PyInt{Value: uint64(j.EmblemColor[1])},
		marshal.PyInt{Value: uint64(j.EmblemShape[2])},
		marshal.PyInt{Value: uint64(j.EmblemColor[2])},
	}}
}

// paintshopStationOK reports whether the pilot is docked at a station with the Paintshop bit.
func paintshopStationOK(ctx context.Context, cc *callCtx) (int64, bool) {
	if cc.stationID == nil || *cc.stationID == 0 || cc.sqldb == nil {
		return 0, false
	}
	bits, err := evedb.GetStationItemBits(ctx, cc.sqldb, *cc.stationID)
	if err != nil {
		log.Printf("[%s] paintshop: %v", cc.addr, err)
		return *cc.stationID, false
	}
	return *cc.stationID, bits.ServiceMask&evedb.PaintshopServiceBit != 0
}

// paintshopShip reads the ship and checks the pilot may paint it at stationID.
func paintshopShip(ctx context.Context, cc *callCtx, shipID, stationID int64) (*evedb.PaintshopShip, error) {
	ship, err := evedb.GetPaintshopShip(ctx, cc.sqldb, shipID)
	if err != nil {
		return nil, err
	}
	switch {
	case ship == nil || ship.CategoryID != 6:
		return nil, errPaintshop("The Paintshop only paints ships.")
	case ship.GroupID == paintshopGroupCapsule:
		return nil, errPaintshop("Board a ship first: the Paintshop does not paint capsules.")
	case ship.OwnerID != cc.charID:
		return nil, errPaintshop("You can only paint a ship you own.")
	case ship.LocationID != stationID:
		return nil, errPaintshop("The ship must be in this station's hangar.")
	case !ship.Singleton:
		return nil, errPaintshop("The ship must be assembled.")
	case ship.URL3D == "":
		return nil, errPaintshop("This ship has no model to paint.")
	}
	return ship, nil
}

func paintshopGetOptions(cc *callCtx, shipID int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	enabled := paintshopEnabled() && paintshopUp.Load()
	stationID, stationOK := paintshopStationOK(ctx, cc)
	reason := ""
	var ship *evedb.PaintshopShip
	switch {
	case !enabled:
		reason = "The Paintshop is closed."
	case !stationOK:
		reason = "This station has no Paintshop."
	default:
		var err error
		ship, err = paintshopShip(ctx, cc, shipID, stationID)
		if err != nil {
			var pe errPaintshop
			if !errors.As(err, &pe) {
				log.Printf("[%s] paintshop.GetOptions ship=%d: %v", cc.addr, shipID, err)
			}
			reason = err.Error()
		}
	}

	var liveries, paints, shapes []marshal.PyRep
	stock := ""
	if ship != nil {
		stock = ship.URL3D
		for _, l := range paintshopLiveriesFor(ship.URL3D) {
			liveries = append(liveries, marshal.PyTuple{Items: []marshal.PyRep{
				marshal.PyString{Value: l.Key}, marshal.PyString{Value: l.Label}, marshal.PyString{Value: l.URL},
			}})
		}
	}
	for _, p := range paintshopPaints {
		paints = append(paints, marshal.PyTuple{Items: []marshal.PyRep{
			marshal.PyInt{Value: uint64(p.GraphicID)}, marshal.PyString{Value: p.Name}, marshal.PyString{Value: p.URL},
		}})
	}
	for _, p := range paintshopShapes {
		shapes = append(shapes, marshal.PyTuple{Items: []marshal.PyRep{
			marshal.PyInt{Value: uint64(p.GraphicID)}, marshal.PyString{Value: p.URL},
		}})
	}
	cur, _ := paintshopJob(shipID)
	if ship != nil && cur.TypeID != 0 && cur.TypeID != ship.TypeID {
		cur = evedb.PaintshopJob{}
	}
	fees := paintshopFees()
	return server.SendCallRsp(cc.c, cc.pkt, cc.accountID, paintshopDict(
		"enabled", marshal.PyBool{Value: reason == ""},
		"reason", marshal.PyString{Value: reason},
		"stock", marshal.PyString{Value: stock},
		"liveries", marshal.PyList{Items: liveries},
		"paints", marshal.PyList{Items: paints},
		"shapes", marshal.PyList{Items: shapes},
		"fees", marshal.PyTuple{Items: []marshal.PyRep{
			marshal.PyReal{Value: fees.Livery}, marshal.PyReal{Value: fees.Primary},
			marshal.PyReal{Value: fees.Secondary}, marshal.PyReal{Value: fees.Emblem},
		}},
		"current", paintshopCurrentRep(cur),
	))
}

func paintshopGetPaint(cc *callCtx, idsRep marshal.PyRep) error {
	var ids []marshal.PyRep
	switch v := idsRep.(type) {
	case marshal.PyList:
		ids = v.Items
	case marshal.PyTuple:
		ids = v.Items
	}
	out := marshal.PyDict{}
	if paintshopEnabled() && paintshopUp.Load() {
		for _, r := range ids {
			id := argInt64(r)
			if j, ok := paintshopJob(id); ok {
				out.Items = append(out.Items, marshal.DictEntry{Key: marshal.PyInt{Value: uint64(id)}, Value: paintshopPaintRep(j)})
			}
		}
	}
	return server.SendCallRsp(cc.c, cc.pkt, cc.accountID, out)
}

// paintshopFee is what changing old into new costs: each slot that changes to something other
// than stock is charged its fee. Going back to stock is free.
// The emblem is one slot: any change to its layers that leaves an emblem costs the fee once.
func paintshopFee(old, new evedb.PaintshopJob, fees paintshopFeeSet) float64 {
	var fee float64
	if new.LiveryKey != old.LiveryKey && new.LiveryKey != "" {
		fee += fees.Livery
	}
	if new.PrimaryID != old.PrimaryID && new.PrimaryID != 0 {
		fee += fees.Primary
	}
	if new.SecondaryID != old.SecondaryID && new.SecondaryID != 0 {
		fee += fees.Secondary
	}
	if (new.EmblemShape != old.EmblemShape || new.EmblemColor != old.EmblemColor) && new.HasEmblem() {
		fee += fees.Emblem
	}
	return fee
}

// paintshopSameLook reports whether two jobs look the same.
func paintshopSameLook(a, b evedb.PaintshopJob) bool {
	return a.LiveryKey == b.LiveryKey && a.PrimaryID == b.PrimaryID && a.SecondaryID == b.SecondaryID &&
		a.EmblemShape == b.EmblemShape && a.EmblemColor == b.EmblemColor
}

// paintshopValidate checks a requested job against what the ship's hull can wear.
func paintshopValidate(stockURL string, j evedb.PaintshopJob, paintOK map[int64]bool, shapeOK map[int64]string) error {
	liveryKey := j.LiveryKey
	if liveryKey != "" {
		found := false
		for _, l := range paintshopLiveriesFor(stockURL) {
			if l.Key == liveryKey {
				found = true
				break
			}
		}
		if !found {
			return errPaintshop("That livery does not fit this hull.")
		}
	}
	for _, id := range append([]int64{j.PrimaryID, j.SecondaryID}, j.EmblemColor[:]...) {
		if id != 0 && !paintOK[id] {
			return errPaintshop("That paint is not in stock.")
		}
	}
	for i, s := range j.EmblemShape {
		if s != 0 {
			if _, ok := shapeOK[s]; !ok {
				return errPaintshop("That emblem shape is not in the catalog.")
			}
		} else if j.EmblemColor[i] != 0 {
			return errPaintshop("Pick a shape for an emblem layer before its colour.")
		}
	}
	return nil
}

func paintshopApply(cc *callCtx, shipID int64, want evedb.PaintshopJob) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	refuse := func(err error) error {
		var pe errPaintshop
		if !errors.As(err, &pe) {
			if _, ok := evedb.AsClientMsg(err); !ok {
				log.Printf("[%s] paintshop.Apply char=%d ship=%d: %v", cc.addr, cc.charID, shipID, err)
			}
		}
		return refuseErr(cc.c, cc.pkt, cc.accountID, err)
	}
	if !paintshopEnabled() || !paintshopUp.Load() {
		return refuse(errPaintshop("The Paintshop is closed."))
	}
	stationID, ok := paintshopStationOK(ctx, cc)
	if !ok {
		return refuse(errPaintshop("This station has no Paintshop."))
	}

	paintshopApplyMu.Lock()
	defer paintshopApplyMu.Unlock()

	ship, err := paintshopShip(ctx, cc, shipID, stationID)
	if err != nil {
		return refuse(err)
	}
	if err := paintshopValidate(ship.URL3D, want, paintshopPaintSet, paintshopShapeURLs); err != nil {
		return refuse(err)
	}
	old, hadOld := paintshopJob(shipID)
	if hadOld && old.TypeID != ship.TypeID {
		old, hadOld = evedb.PaintshopJob{}, false
	}
	next := evedb.PaintshopJob{
		ItemID: shipID, TypeID: ship.TypeID, OwnerID: cc.charID,
		LiveryKey: want.LiveryKey, PrimaryID: want.PrimaryID, SecondaryID: want.SecondaryID,
		EmblemShape: want.EmblemShape, EmblemColor: want.EmblemColor,
		PaidISK: old.PaidISK, Updated: time.Now().Unix(),
	}
	fee := paintshopFee(old, next, paintshopFees())
	next.PaidISK += fee

	balance := evedb.CharBalance(ctx, cc.sqldb, cc.charID)
	if !paintshopSameLook(next, old) {
		// Row first, then the charge: a failed charge puts the old row back, and a failed write
		// never takes ISK.
		if err := evedb.SavePaintshopJob(ctx, cc.sqldb, next); err != nil {
			return refuse(err)
		}
		if fee > 0 {
			b, err := evedb.ChargeStationFee(ctx, cc.sqldb, cc.charID, stationID, fee, evedb.PaintshopRefType, "Paintshop")
			if err != nil {
				restore := old
				if !hadOld {
					restore = evedb.PaintshopJob{ItemID: shipID}
				}
				if rerr := evedb.SavePaintshopJob(ctx, cc.sqldb, restore); rerr != nil {
					log.Printf("[%s] paintshop.Apply ship=%d: restoring the old paint after a failed charge: %v", cc.addr, shipID, rerr)
				}
				return refuse(err)
			}
			balance = b
		}
		paintshopRemember(next)
		log.Printf("[%s] paintshop.Apply char=%d ship=%d type=%d livery=%q paint=%d/%d emblem=%v/%v fee=%.0f",
			cc.addr, cc.charID, shipID, ship.TypeID, next.LiveryKey, next.PrimaryID, next.SecondaryID,
			next.EmblemShape, next.EmblemColor, fee)
	}
	if err := server.SendCallRsp(cc.c, cc.pkt, cc.accountID, paintshopDict(
		"charged", marshal.PyReal{Value: fee},
		"balance", marshal.PyReal{Value: balance},
		"current", paintshopCurrentRep(next),
		"paint", paintshopPaintRep(next),
	)); err != nil {
		return err
	}
	if fee > 0 {
		server.PushCashBalance(cc.c, cc.accountID, cc.charID, balance)
	}
	return nil
}
