package main

import (
	"regexp"
	"strings"
	"testing"

	evedb "gurimoon/db"
	"gurimoon/destiny"
	"gurimoon/marshal"
)

func TestPaintshopClientPatchWellFormed(t *testing.T) {
	src := paintshopPy
	if strings.Contains(src, "\r") || strings.Contains(src, "\t") {
		t.Error("paintshopPy has a CR or a tab; Python 2.3 indentation here is spaces, LF only")
	}
	if !strings.Contains(src, "\ndef _gm_paintshop():\n") {
		t.Error("paintshopPy does not define _gm_paintshop()")
	}
	if !strings.HasSuffix(src, "\n    return 1\n") {
		t.Error("_gm_paintshop() does not end in return 1")
	}
	// Python 2.4+ constructs the client cannot parse or run.
	bad := regexp.MustCompile(`(^|[^\w.])(sorted|reversed|any|all|set)\(|^with |^@`)
	for _, line := range strings.Split(src, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "#") {
			continue
		}
		if m := bad.FindString(l); m != "" {
			t.Errorf("paintshopPy uses %q: %s", m, l)
		}
	}
}

func TestPaintshopFee(t *testing.T) {
	stock := evedb.PaintshopJob{}
	painted := evedb.PaintshopJob{LiveryKey: "model/ship/x/af4_sarum.blue", PrimaryID: 671, SecondaryID: 672}
	cases := []struct {
		name     string
		old, new evedb.PaintshopJob
		want     float64
	}{
		{"all three new", stock, painted, 700},
		{"no change", painted, painted, 0},
		{"back to stock is free", painted, stock, 0},
		{"one slot", painted, evedb.PaintshopJob{LiveryKey: painted.LiveryKey, PrimaryID: 673, SecondaryID: 672}, 200},
		{"slot to model colour is free", painted, evedb.PaintshopJob{LiveryKey: painted.LiveryKey, PrimaryID: 0, SecondaryID: 672}, 0},
		{"new emblem", stock, evedb.PaintshopJob{EmblemShape: [3]int64{420}}, 30},
		{"three layers cost one fee", stock, evedb.PaintshopJob{EmblemShape: [3]int64{420, 421, 422}}, 30},
		{"emblem recoloured", evedb.PaintshopJob{EmblemShape: [3]int64{420}}, evedb.PaintshopJob{EmblemShape: [3]int64{420}, EmblemColor: [3]int64{671}}, 30},
		{"emblem removed is free", evedb.PaintshopJob{EmblemShape: [3]int64{420}, EmblemColor: [3]int64{671}}, stock, 0},
	}
	fees := paintshopFeeSet{Livery: 500, Primary: 200, Secondary: 0, Emblem: 30}
	for _, c := range cases {
		if got := paintshopFee(c.old, c.new, fees); got != c.want {
			t.Errorf("%s: fee %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPaintshopHullAndCatalog(t *testing.T) {
	if got := paintshopHull(`res:\Model\Ship\Amarr\AF4\af4_T2a.blue`); got != "af4" {
		t.Errorf("hull %q, want af4", got)
	}
	if got := paintshopHull("res:/Model/Ship/Amarr/AF4/AF4.blue"); got != "af4" {
		t.Errorf("hull %q, want af4", got)
	}
	if len(paintshopCatalog) == 0 {
		t.Fatal("empty livery catalog")
	}
	for hull, list := range paintshopCatalog {
		seen := map[string]bool{}
		for _, l := range list {
			if l.Key != paintshopKey(l.URL) {
				t.Errorf("%s: key %q does not match url %q", hull, l.Key, l.URL)
			}
			if paintshopHull(l.URL) != hull {
				t.Errorf("%s: livery %q belongs to hull %q", hull, l.URL, paintshopHull(l.URL))
			}
			if seen[l.Label] {
				t.Errorf("%s: label %q twice", hull, l.Label)
			}
			seen[l.Label] = true
		}
	}
	// A ship never sees its own stock model in the list.
	for hull, list := range paintshopCatalog {
		stock := list[0].URL
		for _, l := range paintshopLiveriesFor(stock) {
			if l.Key == paintshopKey(stock) {
				t.Errorf("%s: stock model %q offered as a livery", hull, stock)
			}
		}
	}
}

func TestPaintshopValidate(t *testing.T) {
	var hull string
	var stock, livery string
	for h, list := range paintshopCatalog {
		if len(list) >= 2 {
			hull, stock, livery = h, list[0].URL, list[1].Key
			break
		}
	}
	if hull == "" {
		t.Skip("no hull with two liveries")
	}
	ok := map[int64]bool{671: true}
	shapes := map[int64]string{420: "res:/UI/Station/Paintshop/Lib/LayerShape/5.blue"}
	type J = evedb.PaintshopJob
	if err := paintshopValidate(stock, J{LiveryKey: livery, PrimaryID: 671, EmblemShape: [3]int64{420, 0, 420}, EmblemColor: [3]int64{671, 0, 0}}, ok, shapes); err != nil {
		t.Errorf("valid job refused: %v", err)
	}
	for name, j := range map[string]J{
		"foreign livery":      {LiveryKey: "model/ship/nope/zz9_x.blue"},
		"unknown paint":       {PrimaryID: 999},
		"unknown shape":       {EmblemShape: [3]int64{0, 999}},
		"unknown emblem tint": {EmblemShape: [3]int64{420}, EmblemColor: [3]int64{999}},
		"tint without shape":  {EmblemColor: [3]int64{0, 0, 671}},
	} {
		if err := paintshopValidate(stock, j, ok, shapes); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPaintshopSlimKey(t *testing.T) {
	saved := paintshopJobs
	defer func() { paintshopJobs = saved; paintshopUp.Store(false) }()
	var key string
	for k := range paintshopByKey {
		key = k
		break
	}
	paintshopJobs = map[int64]evedb.PaintshopJob{900: {ItemID: 900, TypeID: 587, LiveryKey: key, PrimaryID: 671}}
	paintshopUp.Store(true)

	if _, ok := paintshopSlimKey(destiny.SlimItem{ItemID: 900, TypeID: 587, CategoryID: 6}); !ok {
		t.Fatal("painted ship has no paint key")
	}
	if _, ok := paintshopSlimKey(destiny.SlimItem{ItemID: 900, TypeID: 588, CategoryID: 6}); ok {
		t.Error("reused itemID of another type kept the paint")
	}
	if _, ok := paintshopSlimKey(destiny.SlimItem{ItemID: 901, TypeID: 587, CategoryID: 6}); ok {
		t.Error("unpainted ship got a paint key")
	}
	e, _ := paintshopSlimKey(destiny.SlimItem{ItemID: 900, TypeID: 587, CategoryID: 6})
	tup, ok := e.Value.(marshal.PyTuple)
	if !ok {
		t.Fatalf("paint key is %#v, want a tuple", e.Value)
	}
	if len(tup.Items) != 4 {
		t.Fatalf("paint key has %d items, want 4", len(tup.Items))
	}
	if em, ok := tup.Items[3].(marshal.PyTuple); !ok || len(em.Items) != 0 {
		t.Errorf("emblem of an emblem-less ship is %#v, want ()", tup.Items[3])
	}
	if _, ok := tup.Items[0].(marshal.PyString); !ok {
		t.Errorf("livery url is %#v, want a string", tup.Items[0])
	}
}
