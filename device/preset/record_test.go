package preset

import "testing"

func mkWords(sp *Spec, i int, vals ...int) Module {
	w := make([]int, sp.Words[i]-2)
	copy(w, vals)
	return Module{On: true, Type: 1, Words: w}
}

func TestRecordRoundtripCore(t *testing.T) {
	sp := &Core
	p := Empty(sp)
	p.Slot = 151
	p.Name = "MY TONE"
	p.Modules[0] = mkWords(sp, 0, 10, 20, 30, 40)
	p.Modules[5] = mkWords(sp, 5, 16, 16, 16, -1&0xffff, 16, 0, 0, 0, 0) // exercise 16-bit values
	p.Modules[8] = mkWords(sp, 8, 0, 65535, 1000, 2500)
	p.Exp = [6]int{1, 10, 0, 1, 0, 100}

	rec, err := EncodeRecord(sp, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec) != 159 {
		t.Fatalf("record length %d, want 159", len(rec))
	}
	q, err := DecodeRecord(sp, rec)
	if err != nil {
		t.Fatal(err)
	}
	if d := Diff(p, q); len(d) != 0 {
		t.Fatalf("roundtrip diff: %v", d)
	}
}

func TestRecordGuards(t *testing.T) {
	sp := &Core
	p := Empty(sp)
	p.Name = "0123456789012345" // 16 > 14
	if _, err := EncodeRecord(sp, p); err == nil {
		t.Error("overlong name accepted")
	}
	p.Name = "bäd name"
	if _, err := EncodeRecord(sp, p); err == nil {
		t.Error("non-ASCII name accepted")
	}
	p.Name = "ok"
	p.Modules[3].Words = append(p.Modules[3].Words, 7) // wrong region size
	if _, err := EncodeRecord(sp, p); err == nil {
		t.Error("wrong region size accepted")
	}
	if _, err := DecodeRecord(sp, make([]byte, 100)); err == nil {
		t.Error("short record accepted")
	}
}

func TestLiveDecode(t *testing.T) {
	sp := &Core
	// [slot=3, page=5] + modules all zero + exp 1,10,0,1,0,100
	data := make([]byte, 2+2*66+12)
	data[0], data[1] = 3, 5
	off := 2 + 2*66
	put := func(i, v int) { data[off+i*2], data[off+i*2+1] = byte(v), byte(v>>8) }
	for i, v := range []int{1, 10, 0, 1, 0, 100} {
		put(i, v)
	}
	p, err := DecodeLive(sp, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Slot != 3 || p.Page != 5 {
		t.Fatalf("slot/page = %d/%d", p.Slot, p.Page)
	}
	if p.Exp != [6]int{1, 10, 0, 1, 0, 100} {
		t.Fatalf("exp = %v", p.Exp)
	}
	for i, m := range p.Modules {
		if len(m.Words) != sp.Words[i]-2 {
			t.Fatalf("module %d has %d words", i, len(m.Words))
		}
	}
}

func TestNameCodec(t *testing.T) {
	if got := DecodeName([]byte("ABCD\xff\xff\x00ff")); got != "ABCD" {
		t.Errorf("DecodeName = %q", got)
	}
	b, err := EncodeName("HI", 14)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 14 || b[2] != 0x00 {
		t.Errorf("padding wrong: %v", b)
	}
	if _, known := ForModel("DNAfx GiT Advanced"); !known {
		t.Error("Advanced model unresolved")
	}
}

func TestFactoryGuard(t *testing.T) {
	if Core.IsUserSlot(150) || !Core.IsUserSlot(151) || Core.IsUserSlot(201) {
		t.Error("user slot boundary wrong")
	}
}
