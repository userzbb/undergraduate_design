package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestFlexUint64Unmarshal(t *testing.T) {
	cases := []struct {
		raw     string
		want    uint64
		wantSet bool
		wantErr bool
	}{
		{`"0x40000000"`, 0x40000000, true, false},
		{`1073741824`, 0x40000000, true, false},
		{`null`, 0, false, false},
		{`"not-a-number"`, 0, false, true},
		{`true`, 0, false, true},
	}
	for _, tc := range cases {
		var f flexUint64
		err := json.Unmarshal([]byte(tc.raw), &f)
		if (err != nil) != tc.wantErr {
			t.Errorf("unmarshal %s: err=%v wantErr=%v", tc.raw, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && (f.value != tc.want || f.set != tc.wantSet) {
			t.Errorf("unmarshal %s: got value=0x%x set=%v, want 0x%x set=%v", tc.raw, f.value, f.set, tc.want, tc.wantSet)
		}
	}
}

func TestLoadFileConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{"udp":":9100","devmem":"/dev/mem","pl_base":"0x40000000","asr_url":"http://192.168.7.1:8765","asr_language":"zh"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fc, ok := loadFileConfig(path, t.Logf)
	if !ok {
		t.Fatal("config not loaded")
	}
	if fc.UDP != ":9100" || fc.DevMem != "/dev/mem" || !fc.PLBase.set || fc.PLBase.value != 0x40000000 ||
		fc.ASRURL != "http://192.168.7.1:8765" || fc.ASRLanguage != "zh" {
		t.Fatalf("config = %+v", fc)
	}

	// Missing file is ignored.
	if _, ok := loadFileConfig(filepath.Join(dir, "missing.json"), t.Logf); ok {
		t.Fatal("missing config reported loaded")
	}
	// Invalid JSON is logged and ignored.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadFileConfig(bad, t.Logf); ok {
		t.Fatal("invalid config reported loaded")
	}
}
