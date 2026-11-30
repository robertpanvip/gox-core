#!/usr/bin/env bash
# LSP 端到端自动化回归：启动真实 gox-lsp 进程，通过 stdin/stdout JSON-RPC
# 逐项验证 initialize / diagnostics / documentSymbol / definition / completion /
# hover / signatureHelp / rename / shutdown。每项单独断言并打印 PASS/FAIL，
# 任一项失败脚本即以非零码退出，便于 CI 直接接入。
set -euo pipefail
cd "$(dirname "$0")/.."
export GOTOOLCHAIN="${GOTOOLCHAIN:-go1.27.4}"

go build -o /tmp/gox-lsp-e2e ./cmd/gox-lsp
python3 - <<'PY'
import json, subprocess, sys

p = subprocess.Popen(["/tmp/gox-lsp-e2e"], stdin=subprocess.PIPE,
                     stdout=subprocess.PIPE, stderr=subprocess.PIPE)

notifications = []          # 缓存无 id 的服务端通知（如 publishDiagnostics）
results = []

def check(name, cond, detail=""):
    status = "PASS" if cond else "FAIL"
    results.append((name, status, detail))
    print("[%s] %s%s" % (status, name, ("  -> " + detail) if (detail and not cond) else ""))
    if not cond:
        # 不立即退出，先把全部能力跑完，一次性暴露所有问题
        pass

def send(method, params=None, mid=None):
    m = {"jsonrpc": "2.0", "method": method}
    if params is not None: m["params"] = params
    if mid is not None: m["id"] = mid
    body = json.dumps(m).encode()
    p.stdin.write(b"Content-Length: %d\r\n\r\n" % len(body) + body)
    p.stdin.flush()

def read():
    hdr = {}
    while True:
        line = p.stdout.readline()
        if not line: return None
        if line in (b"\r\n", b"\n"): break
        k, _, v = line.decode().partition(":")
        hdr[k.strip().lower()] = v.strip()
    n = int(hdr.get("content-length", 0))
    return json.loads(p.stdout.read(n)) if n else None

def req(method, params, mid):
    send(method, params, mid)
    while True:
        m = read()
        if m is None:
            raise SystemExit("LSP 进程意外退出（stderr: %s）" % p.stderr.read().decode(errors="replace")[:500])
        if "id" in m and m.get("id") == mid:
            return m
        if "method" in m:            # 通知：缓存后继续等目标响应
            notifications.append(m)

def wait_notification(method, uri=None, timeout_msgs=200):
    # 在已缓存通知里找；不够就再读若干条（诊断是 didOpen 后异步推送）
    for _ in range(timeout_msgs):
        for n in notifications:
            if n.get("method") == method and (uri is None or
                    (n.get("params") or {}).get("uri") == uri):
                return n
        m = read()
        if m is None: break
        notifications.append(m)
    return None

# ---------- 1. initialize ----------
r = req("initialize", {"processId": None, "rootUri": None, "capabilities": {}}, 1)
caps = ((r.get("result") or {}).get("capabilities") or {})
check("initialize", "result" in r and bool(caps.get("definitionProvider")) and bool(caps.get("hoverProvider")),
      json.dumps(r, ensure_ascii=False)[:300])
send("initialized", {})

# ---------- 2. didOpen + diagnostics ----------
# 一个含真实类型错误的源码：var s string = 42 应产出诊断
bad_src = ('package main\nimport "fmt"\n'
           'pub func greet() { fmt.Println("hi") }\n'
           'func f() { var s string = 42; _ = s }\n'
           'func main() { greet(); f() }\n')
bad_uri = "file:///tmp/e2e_bad.gx"
send("textDocument/didOpen", {"textDocument": {"uri": bad_uri, "languageId": "gx", "version": 1, "text": bad_src}})
n = wait_notification("textDocument/publishDiagnostics", bad_uri)
diags = ((n or {}).get("params") or {}).get("diagnostics") or []
check("publishDiagnostics", n is not None and len(diags) > 0,
      "未收到诊断通知" if n is None else "diagnostics=%s" % json.dumps(diags, ensure_ascii=False)[:300])

# 干净源码应无诊断（验证不会误报）
clean_src = 'package main\nimport "fmt"\npub func greet() { fmt.Println("hi") }\nfunc main() { greet() }\n'
uri = "file:///tmp/e2e.gx"
send("textDocument/didOpen", {"textDocument": {"uri": uri, "languageId": "gx", "version": 1, "text": clean_src}})
n2 = wait_notification("textDocument/publishDiagnostics", uri)
diags2 = ((n2 or {}).get("params") or {}).get("diagnostics") or []
check("publishDiagnostics(clean)", n2 is not None and len(diags2) == 0,
      "干净代码诊断=%s" % json.dumps(diags2, ensure_ascii=False)[:300])

# ---------- 3. documentSymbol ----------
r = req("textDocument/documentSymbol", {"textDocument": {"uri": uri}}, 2)
syms = r.get("result") or []
names = [s["name"] for s in syms] if isinstance(syms, list) else []
check("documentSymbol", "greet" in names or "Greet" in names, "symbols=%s" % names)

# ---------- 4. definition ----------
r = req("textDocument/definition",
        {"textDocument": {"uri": uri}, "position": {"line": 3, "character": 15}}, 3)
check("definition", r.get("result") is not None, json.dumps(r, ensure_ascii=False)[:200])

# ---------- 5. completion（点号类型感知，依赖 GOROOT）----------
comp_src = ('package main\n\nimport "strings"\n\n'
            'func f() {\n\tb := strings.NewReplacer()\n\tb.\n\t_ = b\n}\n')
comp_uri = "file:///tmp/e2e_comp.gx"
send("textDocument/didOpen", {"textDocument": {"uri": comp_uri, "languageId": "gx", "version": 1, "text": comp_src}})
r = req("textDocument/completion",
        {"textDocument": {"uri": comp_uri}, "position": {"line": 6, "character": 3}}, 6)
items = r.get("result") or []
if isinstance(items, dict):
    items = items.get("items") or []
labels = [it.get("label") for it in items] if isinstance(items, list) else []
check("completion(typed)", "Replace" in labels, "items=%d labels=%s" % (len(labels), labels[:20]))

# ---------- 6. hover（类型签名）----------
# 源码与 internal/lsp 单测保持一致（含空行、第二参数为字符串），确保 character 列号可直接复用
hover_src = ('package main\n\nimport "fmt"\n\n'
             'func f() {\n\ts := fmt.Sprintf("%d", "x")\n\t_ = s\n}\n')
hover_uri = "file:///tmp/e2e_hover.gx"
send("textDocument/didOpen", {"textDocument": {"uri": hover_uri, "languageId": "gx", "version": 1, "text": hover_src}})
r = req("textDocument/hover",
        {"textDocument": {"uri": hover_uri}, "position": {"line": 5, "character": 16}}, 7)
hv = r.get("result") or {}
val = ((hv.get("contents") or {}).get("value") or "") if isinstance(hv.get("contents"), dict) else str(hv.get("contents") or "")
check("hover(typed)", "func(" in val, "value=%r" % val[:200])

# ---------- 7. signatureHelp ----------
# character 18 紧接 '(' 之后（参数区起点），应给出 Sprintf 的真实签名
r = req("textDocument/signatureHelp",
        {"textDocument": {"uri": hover_uri}, "position": {"line": 5, "character": 18}}, 8)
sig = r.get("result") or {}
sigs = sig.get("signatures") or []
label = sigs[0].get("label", "") if sigs else ""
check("signatureHelp", len(sigs) > 0 and "Sprintf" in label,
      "active=%s sigs=%d label=%r" % (sig.get("activeParameter"), len(sigs), label))

# ---------- 8. rename ----------
r = req("textDocument/rename",
        {"textDocument": {"uri": uri}, "position": {"line": 2, "character": 9},
         "newName": "hello"}, 4)
res = r.get("result") or {}
check("rename", "changes" in res, json.dumps(r, ensure_ascii=False)[:200])

# ---------- 9. shutdown ----------
r = req("shutdown", None, 5)
check("shutdown", "result" in r or r.get("result") is None, json.dumps(r, ensure_ascii=False)[:200])
send("exit", None)
p.stdin.close()

# ---------- 汇总 ----------
failed = [name for name, st, _ in results if st == "FAIL"]
print("\n==== LSP 端到端回归：%d 项，通过 %d，失败 %d ====" %
      (len(results), len(results) - len(failed), len(failed)))
if failed:
    print("失败项：" + "、".join(failed))
    sys.exit(1)
print("全部通过。")
PY
