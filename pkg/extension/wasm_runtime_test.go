package extension

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildWasmFixture(t *testing.T, source string) VerifiedBundle {
	t.Helper()
	dir := t.TempDir()
	sdk, err := filepath.Abs("../../plugin-sdk")
	if err != nil {
		t.Fatal(err)
	}
	module := "module fleetkite-test-fixture\n\ngo 1.25.0\nrequire github.com/ipadroid/fleetkite/plugin-sdk v0.0.0\nreplace github.com/ipadroid/fleetkite/plugin-sdk => " + strconv.Quote(filepath.ToSlash(sdk)) + "\n"
	for name, content := range map[string]string{"go.mod": module, "main.go": source, manifestName: fixtureManifest} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", "plugin.wasm", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOWORK=off")
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build wasm fixture: %v\n%s", err, log)
	}
	store := Store(t.TempDir())
	bundle, err := store.Install(Directory(dir))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Select(bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

const fixtureManifest = `apiVersion: fleetkite.io/v2
kind: Plugin
id: demo/wasm-fixture
version: 1.0.0
title: Wasm validation fixture
description: Verifies FleetKite task and sandbox behavior
runtime: {type: wasm-wasi, entry: plugin.wasm}
permissions: [facts.read]
argsSchema:
  type: object
  additionalProperties: false
  properties:
    action: {type: string}
    file: {type: string}
examples:
  - name: Read host
    args: {}
`

const guestSource = `package main
import ("context";"crypto/rand";"fmt";"net";"os";"strings";"sync";"time"; "github.com/ipadroid/fleetkite/plugin-sdk/fkplugin")
type args struct { Action string; File string }
func run(ctx context.Context,h *fkplugin.Host,a args)(fkplugin.Output,error){
 if a.Action=="spin" { for {} }
 if a.Action=="sleep" { time.Sleep(time.Hour) }
 if a.Action=="host_sleep_ok" {
  if err:=h.Sleep(ctx,0);err!=nil { return fkplugin.Output{},err }
  start:=time.Now()
  if err:=h.Sleep(ctx,10*time.Millisecond);err!=nil { return fkplugin.Output{},err }
  if elapsed:=time.Since(start);elapsed<10*time.Millisecond {
   return fkplugin.Output{},fmt.Errorf("host sleep returned early: %v",elapsed)
  }
  return fkplugin.OK("host slept").WithData(map[string]any{"check":h.Mode().Check}),nil
 }
 if a.Action=="host_sleep_long" {
  if err:=h.Sleep(ctx,30*time.Second);err!=nil { return fkplugin.Output{},err }
  return fkplugin.OK("unexpected"),nil
 }
 if a.Action=="host_sleep_call_deadline" {
  callCtx,cancel:=context.WithTimeout(ctx,25*time.Millisecond)
  defer cancel()
  _ = h.Sleep(callCtx,10*time.Second)
  return fkplugin.OK("swallowed"),nil
 }
 if a.Action=="std_all" {
  yVal,err:=h.Std().Codec().YAML().Parse(ctx,"ports:\n  - 80\n  - 443\n")
  if err!=nil { return fkplugin.Output{},err }
  yStr,err:=h.Std().Codec().YAML().Stringify(ctx,yVal)
  if err!=nil { return fkplugin.Output{},err }
  tStr,err:=h.Std().Codec().TOML().Stringify(ctx,map[string]any{"name":"kite","ports":[]int{80,443}})
  if err!=nil { return fkplugin.Output{},err }
  tVal,err:=h.Std().Codec().TOML().Parse(ctx,tStr)
  if err!=nil { return fkplugin.Output{},err }
  iStr,err:=h.Std().Codec().INI().Stringify(ctx,map[string]map[string]string{"demo":{"k":"v"}})
  if err!=nil { return fkplugin.Output{},err }
  iVal,err:=h.Std().Codec().INI().Parse(ctx,iStr)
  if err!=nil { return fkplugin.Output{},err }
  bEnc,err:=h.Std().Codec().Base64().Encode(ctx,"你好")
  if err!=nil { return fkplugin.Output{},err }
  bDec,err:=h.Std().Codec().Base64().Decode(ctx,bEnc)
  if err!=nil { return fkplugin.Output{},err }
  hash,err:=h.Std().Crypto().Bcrypt(ctx,"pw")
  if err!=nil { return fkplugin.Output{},err }
  sha,err:=h.Std().Crypto().SHA256(ctx,"abc")
  if err!=nil { return fkplugin.Output{},err }
  hmacHex,err:=h.Std().Crypto().HMACSHA256(ctx,"k","msg")
  if err!=nil { return fkplugin.Output{},err }
  sat,err:=h.Std().Ops().SemVer().Satisfies(ctx,"1.3.0","^1.2.0")
  if err!=nil { return fkplugin.Output{},err }
  cmp,err:=h.Std().Ops().SemVer().Compare(ctx,"1.2.0","1.3.0")
  if err!=nil { return fkplugin.Output{},err }
  cidr,err:=h.Std().Ops().Net().ParseCIDR(ctx,"192.0.2.9/24")
  if err!=nil { return fkplugin.Output{},err }
  inNet,err:=h.Std().Ops().Net().Contains(ctx,"192.0.2.0/24","192.0.2.9")
  if err!=nil { return fkplugin.Output{},err }
  cleanP,err:=h.Std().Ops().Path().Clean(ctx,"/a//b/../c")
  if err!=nil { return fkplugin.Output{},err }
  joinP,err:=h.Std().Ops().Path().Join(ctx,"etc","app","conf")
  if err!=nil { return fkplugin.Output{},err }
  rendered,err:=h.Std().Template().Render(ctx,"[[.name]]:[[range .ports]][[.]] [[end]]",tVal,&fkplugin.TemplateOptions{Engine:"gotmpl",Delimiters:[]string{"[[","]]"}})
  if err!=nil { return fkplugin.Output{},err }
  return fkplugin.OK("std ok").WithData(map[string]any{
   "yamlHasPorts": strings.Contains(yStr,"443"),
   "tomlName": tVal["name"],
   "iniVal": iVal["demo"]["k"],
   "b64": bDec,
   "bcryptPrefix": hash[:4],
   "sha": sha,
   "hmac": hmacHex,
   "sat": sat,
   "cmp": cmp,
   "cidr": cidr,
   "inNet": inNet,
   "clean": cleanP,
   "join": joinP,
   "tmpl": rendered,
  }),nil
 }
 if a.Action=="std_bcrypt_limit" {
  for i:=0;i<5;i++ {
   if _,err:=h.Std().Crypto().Bcrypt(ctx,"pw");err!=nil {
    return fkplugin.OK("tried to swallow"),nil
   }
  }
  return fkplugin.OK("unexpected"),nil
 }
 if a.Action=="std_budget" {
  for i:=0;i<257;i++ { _,_=h.Std().Crypto().SHA256(ctx,"x") }
  return fkplugin.OK("tried to swallow"),nil
 }
 if a.Action=="std_invalid_yaml" {
  _,_=h.Std().Codec().YAML().Parse(ctx,"a: &x\n  k: 1\nb: *x\n")
  return fkplugin.OK("tried to swallow"),nil
 }
 if a.Action=="budget" {
  for i:=0;i<257;i++ { _=h.Log().Debug("budget fixture") }
  return fkplugin.OK("tried to swallow the budget error"),nil
 }
 if a.Action=="diagnostic" {
  for i:=0;i<65;i++ { fmt.Print(string(make([]byte,1024))) }
  return fkplugin.OK("completed"),nil
 }
 if a.Action=="business" {return fkplugin.Output{},fkplugin.Fail("fixture failed")}
 if a.Action=="panic" {panic("fixture panic")}
 if a.Action=="memory" {
  data:=make([]byte,129<<20)
  for i:=0;i<len(data);i+=4096{ data[i]=1 }
  return fkplugin.OK(fmt.Sprint(data[len(data)-1])),nil
 }
 fmt.Println("diagnostic only")
 if _,err:=os.ReadFile(a.File);err==nil {return fkplugin.Output{},fkplugin.Fail("guest read a controller file")}
 if os.Getenv("FLEETKITE_WASM_TEST_SECRET")!="" {return fkplugin.Output{},fkplugin.Fail("guest inherited controller environment")}
 if c,err:=net.DialTimeout("tcp","127.0.0.1:22",time.Millisecond);err==nil {c.Close();return fkplugin.Output{},fkplugin.Fail("guest connected without approval")}
 var random [16]byte
 if _,err:=rand.Read(random[:]);err!=nil {return fkplugin.Output{},err}
 if !h.HasMethod("host.facts") || !h.HasMethod("host.sleep") || !h.HasMethod("host.std.codec.yaml.parse") || !h.HasMethod("host.std.template.render") || h.HasMethod("host.fs.write") {
  return fkplugin.Output{},fkplugin.Fail("incorrect grants")
 }
 var wg sync.WaitGroup
 errs:=make(chan error,8)
 for range 8 {
  wg.Go(func(){
   f,err:=h.Facts(ctx);if err==nil && f.OSID!="rocky" {err=fmt.Errorf("wrong facts: %s",f.OSID)}
   if err==nil {err=h.Log().Info("serialized reply")}
   errs<-err
  })
 }
 wg.Wait();close(errs)
 for err:=range errs {if err!=nil {return fkplugin.Output{},err}}
 return fkplugin.OK("finished").WithData(map[string]any{"check":h.Mode().Check,"diffMode":h.Mode().Diff}),nil
}
func main(){if err:=fkplugin.ServeTyped(run);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}}
`

type wasmTestHost struct {
	testHost
	logs []string
}

func (h *wasmTestHost) PluginLog(_ context.Context, _, text string) { h.logs = append(h.logs, text) }

func TestWasmSDKContract(t *testing.T) {
	bundle := buildWasmFixture(t, guestSource)
	selected := Selected{Bundle: bundle, Approval: Approval{Grants: []string{FactsRead}}}
	file := filepath.Join(t.TempDir(), "controller-only")
	if err := os.WriteFile(file, []byte("controller-data"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLEETKITE_WASM_TEST_SECRET", "controller-test-value")
	host := &wasmTestHost{}
	result, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"file": file}, Check: true, Diff: true}, host)
	if err != nil || result.Message != "finished" || result.Data["check"] != true || result.Data["diffMode"] != true || host.facts != 1 {
		t.Fatalf("execute %s: output=%+v facts=%d err=%v", runtime.GOOS, result, host.facts, err)
	}
	if len(host.logs) != 9 || !strings.Contains(host.logs[8], "diagnostic only") {
		t.Fatalf("guest diagnostics: %q", host.logs)
	}

	t.Run("validated arguments", func(t *testing.T) {
		arg := &changingArgument{}
		out, err := selected.Execute(t.Context(), Invocation{Args: map[string]any{"action": arg}}, &wasmTestHost{})
		if err != nil || out.Message != "host slept" || arg.calls != 1 {
			t.Fatalf("argument encoded %d times, got %+v, %v", arg.calls, out, err)
		}
	})

	t.Run("shared compilation with separate states", func(t *testing.T) {
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				out, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Check: i%2 == 0}, &wasmTestHost{})
				if err != nil || out.Data["check"] != (i%2 == 0) {
					t.Errorf("guest %d: %+v %v", i, out, err)
				}
			})
		}
		wg.Wait()
	})
	for _, action := range []string{"spin", "sleep"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, err := (Wasm{}).Execute(ctx, selected, Invocation{Args: map[string]any{"action": action}}, &wasmTestHost{})
			if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
				t.Fatalf("cancel: %v", err)
			}
		})
	}
	for _, action := range []string{"business", "panic", "budget", "diagnostic", "memory"} {
		t.Run(action, func(t *testing.T) {
			host := &wasmTestHost{}
			_, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": action}}, host)
			var scriptErr *ScriptError
			switch action {
			case "business":
				if !errors.As(err, &scriptErr) {
					t.Fatalf("expected business error, got %v", err)
				}
			case "panic":
				if err == nil || errors.As(err, &scriptErr) {
					t.Fatalf("expected core panic error, got %v", err)
				}
			case "budget":
				if err == nil || !strings.Contains(err.Error(), "budget") {
					t.Fatalf("expected call budget error, got %v", err)
				}
			case "diagnostic":
				if err != nil || len(host.logs) != 1 || !strings.Contains(host.logs[0], "omitted") {
					t.Fatalf("diagnostic limit: %q %v", host.logs, err)
				}
			case "memory":
				if err == nil {
					t.Fatal("accepted a guest allocation above the linear memory limit")
				}
			}
		})
	}
	if _, err := (Wasm{}).Execute(t.Context(), Selected{Bundle: bundle}, Invocation{}, host); err == nil {
		t.Fatal("executed Wasm without required approval")
	}

	t.Run("host_sleep_ok", func(t *testing.T) {
		for _, check := range []bool{false, true} {
			out, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "host_sleep_ok"}, Check: check}, &wasmTestHost{})
			if err != nil || out.Message != "host slept" || out.Data["check"] != check {
				t.Fatalf("host_sleep_ok check=%v: out=%+v err=%v", check, out, err)
			}
		}
	})
	t.Run("host_sleep_timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := (Wasm{}).Execute(ctx, selected, Invocation{Args: map[string]any{"action": "host_sleep_long"}}, &wasmTestHost{})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
			t.Fatalf("expected timely DeadlineExceeded, got %v in %v", err, time.Since(start))
		}
	})
	t.Run("host_sleep_cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			time.Sleep(30 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		_, err := (Wasm{}).Execute(ctx, selected, Invocation{Args: map[string]any{"action": "host_sleep_long"}}, &wasmTestHost{})
		if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
			t.Fatalf("expected timely Canceled, got %v in %v", err, time.Since(start))
		}
	})
	t.Run("host_sleep_call_deadline", func(t *testing.T) {
		start := time.Now()
		_, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "host_sleep_call_deadline"}}, &wasmTestHost{})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
			t.Fatalf("expected timely call DeadlineExceeded, got %v in %v", err, time.Since(start))
		}
	})
	t.Run("std_all", func(t *testing.T) {
		for _, check := range []bool{false, true} {
			out, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "std_all"}, Check: check}, &wasmTestHost{})
			if err != nil {
				t.Fatalf("std_all check=%v failed: %v", check, err)
			}
			for key, want := range map[string]any{
				"yamlHasPorts": true,
				"tomlName":     "kite",
				"iniVal":       "v",
				"b64":          "你好",
				"bcryptPrefix": "$2a$",
				"sha":          "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
				"hmac":         "bf1a0c1242929b6464a6c0a9ac6298a67e09bd1cd4ef1f182ce0141691fc17a0",
				"sat":          true,
				"cmp":          float64(-1),
				"cidr":         "192.0.2.0/24",
				"inNet":        true,
				"clean":        "/a/c",
				"join":         "etc/app/conf",
				"tmpl":         "kite:80 443 ",
			} {
				if out.Data[key] != want {
					t.Fatalf("check=%v %s = %#v (%T), want %#v (%T)", check, key, out.Data[key], out.Data[key], want, want)
				}
			}
		}
	})
	t.Run("std_bcrypt_limit_and_isolation", func(t *testing.T) {
		if _, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "std_bcrypt_limit"}}, &wasmTestHost{}); err == nil || !strings.Contains(err.Error(), "4 calls") {
			t.Fatalf("expected bcrypt 4-call limit error, got %v", err)
		}
		// 第二个 Wasm 任务仍应可正常使用自身独立的 std 配额。
		if out, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "std_all"}}, &wasmTestHost{}); err != nil || out.Data["bcryptPrefix"] != "$2a$" {
			t.Fatalf("isolated Wasm task failed after previous bcrypt limit: %+v %v", out, err)
		}
	})
	t.Run("std_budget", func(t *testing.T) {
		if _, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "std_budget"}}, &wasmTestHost{}); err == nil || !strings.Contains(err.Error(), "budget") {
			t.Fatalf("expected host call budget error, got %v", err)
		}
	})
	t.Run("std_invalid_yaml", func(t *testing.T) {
		if _, err := (Wasm{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"action": "std_invalid_yaml"}}, &wasmTestHost{}); err == nil || !strings.Contains(err.Error(), "YAML") {
			t.Fatalf("expected YAML alias error, got %v", err)
		}
	})
	t.Run("invocations release shared compilation", func(t *testing.T) {
		engine, err := sharedWasm()
		if err != nil {
			t.Fatal(err)
		}
		engine.mu.Lock()
		defer engine.mu.Unlock()
		if cached := engine.modules[bundle.Digest]; cached == nil || cached.users != 0 {
			t.Fatalf("expected idle cached module after success, failure and cancellation: %+v", cached)
		}
	})
}

func TestWasmOutputReservedKeys(t *testing.T) {
	_, err := decodeWasmOutput([]byte(`{"result":{"data":{"host_operations":[]}}}`))
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("forged host operations: %v", err)
	}
	var data json.RawMessage = []byte(`{"result":{"data":{"value":9007199254740993}}}`)
	if _, err := decodeWasmOutput(data); err == nil {
		t.Fatal("accepted a number outside the safe JSON domain")
	}
}

func TestWasmPackageMetadataBudgetIsIndependent(t *testing.T) {
	files := map[string][]byte{manifestName: []byte(fixtureManifest), "plugin.wasm": {0, 'a', 's', 'm', 1, 0, 0, 0}}
	for i := range 9 {
		files["assets/entry-"+strconv.Itoa(i)] = make([]byte, maxMember)
	}
	if _, err := verify(files); err == nil {
		t.Fatal("accepted assets exceeding the separate metadata budget")
	}
}
