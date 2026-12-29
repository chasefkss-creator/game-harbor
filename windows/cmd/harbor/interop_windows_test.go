package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExportInterop(t *testing.T) {
	to := os.Getenv("GH_EXPORT_INTEROP")
	if to == "" {
		t.Skip("set GH_EXPORT_INTEROP to an empty output directory")
	}
	f := newExportFixture(t)
	f.add("game mod.jar", `{"id":"game","depends":{"lib":"*","minecraft":"*"}}`, "modrinth", "both")
	f.add("lib.jar", `{"id":"library","provides":["lib"]}`, "", "")
	f.add("view.jar", `{"id":"view","environment":"client"}`, "curseforge", "both")
	result, err := f.run("export", exportRequest{Revision: f.revision()})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(result["path"].(string))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"example.mrpack": raw, "code.txt": []byte(result["code"].(string))} {
		out, e := os.OpenFile(filepath.Join(to, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = out.Write(data); e != nil {
			t.Fatal(e)
		}
		out.Close()
	}
}
