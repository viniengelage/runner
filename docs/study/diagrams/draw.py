"""Hand-drawn diagrams for the study book, as grayscale SVG (Kindle screens are e-ink).

    python3 draw.py <out-dir> [en|pt-BR]
"""
import sys
from pathlib import Path

FONT = "Helvetica, Arial, sans-serif"
MONO = "Menlo, Courier, monospace"
out = Path(sys.argv[1])
LANG = sys.argv[2] if len(sys.argv) > 2 else "en"
if LANG not in ("en", "pt-BR"):
    sys.exit(f"unknown language {LANG!r} (want en or pt-BR)")
out.mkdir(parents=True, exist_ok=True)

HATCH = """<defs><pattern id="hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
<rect width="6" height="6" fill="white"/><line x1="0" y1="0" x2="0" y2="6" stroke="#555" stroke-width="2"/></pattern>
<marker id="arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
<path d="M0,0 L10,5 L0,10 z" fill="#222"/></marker></defs>"""


def t(pt, en):
    return pt if LANG == "pt-BR" else en


def svg(name, w, h, body):
    (out / f"{name}.svg").write_text(
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}">'
        f'<rect width="{w}" height="{h}" fill="white"/>{HATCH}{body}</svg>'
    )


def text(x, y, s, size=14, weight="normal", anchor="start", fill="#111", font=FONT, italic=False):
    st = ' font-style="italic"' if italic else ""
    s = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
    return f'<text x="{x}" y="{y}" font-family="{font}" font-size="{size}" font-weight="{weight}" text-anchor="{anchor}" fill="{fill}"{st}>{s}</text>'


def box(x, y, w, h, label="", fill="white", stroke="#222", size=13, dash=False, rx=6, weight="normal", font=FONT):
    d = ' stroke-dasharray="5 4"' if dash else ""
    r = f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{rx}" fill="{fill}" stroke="{stroke}" stroke-width="1.4"{d}/>'
    if label:
        lines = label.split("\n")
        y0 = y + h / 2 - (len(lines) - 1) * (size * 0.6) + size * 0.35
        for i, ln in enumerate(lines):
            r += text(x + w / 2, y0 + i * size * 1.2, ln, size, weight, "middle", font=font)
    return r


def arrow(x1, y1, x2, y2, dash=False, width=1.4):
    d = ' stroke-dasharray="5 4"' if dash else ""
    return f'<line x1="{x1}" y1="{y1}" x2="{x2}" y2="{y2}" stroke="#222" stroke-width="{width}" marker-end="url(#arr)"{d}/>'


def line(x1, y1, x2, y2, color="#999", width=1, dash=None):
    d = f' stroke-dasharray="{dash}"' if dash else ""
    return f'<line x1="{x1}" y1="{y1}" x2="{x2}" y2="{y2}" stroke="{color}" stroke-width="{width}"{d}/>'


# ---------- migration race: without and with advisory lock ----------
def migrate_race():
    W, H = 1000, 560
    b = ""
    waiting = t("esperando", "waiting")
    error = t("ERRO", "ERROR")
    for col, title, steps in [
        (0, t("Sem lock", "Without a lock"), [
            ("A", 70, t("schema existe? não", "schema exists? no")),
            ("B", 70, t("schema existe? não", "schema exists? no")),
            ("A", 150, "CREATE SCHEMA"), ("B", 150, "CREATE SCHEMA"),
            ("A", 230, "ok ✓"), ("B", 230, f"{error}: duplicate key\npg_namespace"),
        ]),
        (500, t("Com pg_advisory_lock", "With pg_advisory_lock"), [
            ("A", 70, t("pega o lock ✓", "takes the lock ✓")), ("B", 70, t("pede o lock…", "asks for the lock…")),
            ("A", 150, t("CREATE SCHEMA\naplica 0001..0004", "CREATE SCHEMA\napplies 0001..0004")), ("B", 150, waiting),
            ("A", 270, t("solta o lock", "releases the lock")), ("B", 340, t("pega o lock ✓", "takes the lock ✓")),
            ("B", 420, t("tudo já aplicado:\nnão faz nada ✓", "all already applied:\ndoes nothing ✓")),
        ]),
    ]:
        b += text(col + 250, 30, title, 20, "bold", "middle")
        for lane, x in (("A", col + 60), ("B", col + 290)):
            b += text(x + 75, 60, t(f"Instância {lane}", f"Instance {lane}"), 14, "bold", "middle", "#444")
            b += line(x + 75, 66, x + 75, 520, "#bbb", 1.5, "3 4")
        for lane, y, label in steps:
            x = col + (60 if lane == "A" else 290)
            if label == waiting:
                b += f'<rect x="{x}" y="{y}" width="150" height="180" rx="6" fill="url(#hatch)" stroke="#222" stroke-width="1.4"/>'
                b += box(x + 20, y + 72, 110, 36, waiting, "white", "#222", 13, weight="bold")
                continue
            hi = 70 if "\n" in label else 54
            fill = "#d9d9d9" if error in label else "white"
            b += box(x, y + 10, 150, hi, label, fill, size=13, weight="bold" if error in label else "normal")
    b += line(500, 20, 500, 545, "#222", 1.2)
    b += text(250, 545, t("As duas checam ao mesmo tempo e as duas tentam criar.", "Both check at the same time and both try to create it."), 13, anchor="middle", italic=True)
    b += text(750, 545, t("Só uma trabalha por vez. A outra encontra tudo pronto.", "Only one works at a time. The other finds everything done."), 13, anchor="middle", italic=True)
    svg("migrate_race", W, H, b)


# ---------- the three claim strategies ----------
def claim_strategies():
    W, H = 1000, 830
    b = ""
    panels = [
        (t("1. Ingênua: SELECT, depois UPDATE", "1. Naive: SELECT, then UPDATE"), [
            ("A", 0, 120, "SELECT 1–5", "white"), ("B", 40, 160, "SELECT 1–5", "white"),
            ("A", 220, 330, "UPDATE 1–5", "white"), ("B", 260, 370, "UPDATE 1–5", "#cfcfcf"),
        ], t("A e B leram as mesmas linhas antes de qualquer UPDATE: os jobs 1–5 rodam duas vezes.",
             "A and B read the same rows before any UPDATE: jobs 1–5 run twice.")),
        ("2. FOR UPDATE", [
            ("A", 0, 320, t("trava 1–5 … commit", "locks 1–5 … commit"), "white"), ("B", 40, 320, "WAIT", "hatch"),
            ("B", 320, 450, t("trava 6–10", "locks 6–10"), "white"),
        ], t("Sem duplicatas, mas B fica parado esperando A soltar as linhas: os workers fazem fila.",
             "No duplicates, but B sits waiting for A to release the rows: the workers line up.")),
        ("3. FOR UPDATE SKIP LOCKED", [
            ("A", 0, 320, t("trava 1–5 … commit", "locks 1–5 … commit"), "white"),
            ("B", 40, 360, t("pula 1–5, trava 6–10", "skips 1–5, locks 6–10"), "white"),
        ], t("B não espera: pula o que está travado e pega o próximo lote. Paralelo e sem duplicatas.",
             "B does not wait: it skips what is locked and takes the next batch. Parallel and no duplicates.")),
    ]
    y0 = 20
    x0, scale = 150, 1.6
    for title, bars, caption in panels:
        b += text(30, y0 + 22, title, 18, "bold")
        for lane, ly in (("A", 50), ("B", 120)):
            b += text(30, y0 + ly + 30, f"Worker {lane}", 14, "bold", fill="#444")
            b += line(x0, y0 + ly + 25, x0 + 760, y0 + ly + 25, "#ccc", 1, "3 4")
        for lane, s, e, label, fill in bars:
            ly = 50 if lane == "A" else 120
            x, w = x0 + s * scale, (e - s) * scale
            if fill == "hatch":
                b += f'<rect x="{x}" y="{y0+ly}" width="{w}" height="50" rx="6" fill="url(#hatch)" stroke="#222" stroke-width="1.4"/>'
                b += box(x + w / 2 - 70, y0 + ly + 12, 140, 26, t("esperando lock", "waiting for lock"), "white", size=12, weight="bold")
            else:
                b += box(x, y0 + ly, w, 50, label, fill, size=13, weight="bold" if fill != "white" else "normal")
                if fill != "white":
                    b += text(x + w + 8, y0 + ly + 31, t("← duplicado!", "← duplicate!"), 13, "bold")
        b += text(30, y0 + 215, caption, 13.5, italic=True)
        y0 += 250
        b += line(20, y0 - 18, W - 20, y0 - 18, "#222", 0.8)
    b += arrow(x0, H - 40, x0 + 760, H - 40)
    b += text(x0 + 380, H - 15, t("tempo", "time"), 13, anchor="middle", fill="#444")
    svg("claim_strategies", W, H, b)


# ---------- deadlock ----------
def deadlock():
    W, H = 900, 380
    b = text(450, 30, t("Deadlock: duas transações, mesmas linhas, ordens diferentes",
                       "Deadlock: two transactions, same rows, different orders"), 17, "bold", "middle")
    b += box(60, 70, 230, 60, t("Transação A\ntravou a linha 3", "Transaction A\nlocked row 3"), "white")
    b += box(610, 70, 230, 60, t("Transação B\ntravou a linha 7", "Transaction B\nlocked row 7"), "white")
    b += box(360, 200, 180, 50, t("linha 7", "row 7"), "#ddd", weight="bold")
    b += box(360, 280, 180, 50, t("linha 3", "row 3"), "#ddd", weight="bold")
    b += arrow(175, 130, 360, 225)
    b += text(200, 190, t("A quer a 7…", "A wants 7…"), 13, italic=True)
    b += arrow(725, 130, 540, 305)
    b += text(640, 190, t("…B quer a 3", "…B wants 3"), 13, italic=True)
    b += text(450, 365, t("Cada uma espera a outra para sempre. O Postgres detecta o ciclo e mata uma (erro 40P01).",
                         "Each one waits for the other forever. Postgres detects the cycle and kills one (error 40P01)."), 13, anchor="middle")
    svg("deadlock", W, H, b)


# ---------- semaphore ----------
def semaphore():
    W, H = 1000, 420
    b = text(500, 30, t("O semáforo: slots := make(chan struct{}, 10)", "The semaphore: slots := make(chan struct{}, 10)"), 18, "bold", "middle", font=MONO)
    b += text(60, 90, t("Fila no Postgres (pending)", "Queue in Postgres (pending)"), 14, "bold")
    for i in range(8):
        b += box(60 + i * 40, 105, 32, 32, "", "white")
    b += text(60, 165, t("…centenas esperando", "…hundreds waiting"), 12, fill="#555", italic=True)
    b += arrow(400, 121, 470, 121)
    b += text(435, 110, "Claim(free)", 12, anchor="middle", font=MONO)
    b += box(480, 70, 460, 110, "", "#f2f2f2", rx=10)
    b += text(495, 92, t("channel com capacidade 10", "channel with capacity 10"), 13, "bold")
    for i in range(10):
        filled = i < 7
        b += box(495 + i * 43, 110, 36, 50, "", "#444" if filled else "white")
    b += text(710, 205, t("7 ocupados · 3 livres → free = 3", "7 taken · 3 free → free = 3"), 14, "bold", "middle")
    rows = [
        (t("ocupar um slot", "take a slot"), "slots <- struct{}{}",
         t("envia: se o canal está cheio, bloquearia", "send: if the channel is full, it would block")),
        (t("liberar um slot", "release a slot"), "<-slots",
         t("recebe: abre espaço para outro job", "receive: makes room for another job")),
        (t("quantos livres", "how many free"), "cap(slots) - len(slots)",
         t("capacidade menos ocupados", "capacity minus taken")),
    ]
    y = 250
    for a, c, d in rows:
        b += text(60, y, a, 14, "bold")
        b += text(240, y, c, 14, font=MONO)
        b += text(560, y, d, 13, fill="#444")
        y += 45
    svg("semaphore", W, H, b)


# ---------- graceful shutdown ----------
def shutdown():
    W, H = 1000, 460
    b = text(500, 30, t("Desligamento gracioso (RUNNER_SHUTDOWN_TIMEOUT)", "Graceful shutdown (RUNNER_SHUTDOWN_TIMEOUT)"), 18, "bold", "middle")
    x0 = 160
    b += line(x0 + 200, 50, x0 + 200, 400, "#222", 2)
    b += text(x0 + 200, 420, "SIGTERM", 14, "bold", "middle")
    b += text(x0 + 200, 438, "(docker stop / Ctrl+C)", 12, anchor="middle", fill="#555")
    b += line(x0 + 560, 50, x0 + 560, 400, "#222", 1.5, "6 4")
    b += text(x0 + 560, 420, "timeout", 14, "bold", "middle")
    http_api = t("API HTTP", "HTTP API")
    lanes = [
        (t("loop de busca", "fetch loop"), [(0, 200, t("buscando jobs", "fetching jobs"), "white")],
         t("para de buscar", "stops fetching")),
        (t("job curto", "short job"), [(80, 330, t("executa até o fim ✓", "runs to the end ✓"), "white")], ""),
        (t("job longo", "long job"), [(40, 560, t("executa…", "runs…"), "white"),
                                      (560, 760, t("abandonado", "abandoned"), "hatch")], ""),
        (http_api, [(0, 200, t("aceitando", "accepting"), "white"), (200, 260, "", "#ccc")],
         t("termina os requests em andamento", "finishes in-flight requests")),
    ]
    y = 70
    for name, bars, note in lanes:
        b += text(20, y + 30, name, 14, "bold")
        for s, e, label, fill in bars:
            if fill == "hatch":
                b += f'<rect x="{x0+s}" y="{y}" width="{e-s}" height="46" rx="6" fill="url(#hatch)" stroke="#222" stroke-width="1.4"/>'
                b += box(x0 + s + 30, y + 10, 140, 26, label, "white", size=12, weight="bold")
            else:
                b += box(x0 + s, y, e - s, 46, label, fill, size=13)
        if note:
            nx = x0 + (275 if name == http_api else 215)
            b += text(nx, y + 30, note, 12, italic=True, fill="#444")
        y += 80
    b += text(500, 455, t("O abandonado fica 'running' no banco para sempre: é o problema que a fase 4 resolve.",
                         "The abandoned one stays 'running' in the database forever: the problem phase 4 solves."), 13, anchor="middle", italic=True)
    svg("shutdown", W, H, b)


# ---------- lab results (real numbers from the experiment) ----------
def lab_results():
    data = [(t("SELECT, depois UPDATE", "SELECT, then UPDATE"), 740, 2065), ("FOR UPDATE", 803, 0), ("FOR UPDATE SKIP LOCKED", 127, 0)]
    W, H = 1000, 380
    b = text(500, 30, t("Resultado real: 300 jobs, 8 workers, lotes de 5, 10 ms de latência",
                       "Real result: 300 jobs, 8 workers, batches of 5, 10 ms of latency"), 17, "bold", "middle")
    x0, maxv = 290, 850
    for i, (name, ms, dup) in enumerate(data):
        y = 70 + i * 95
        b += text(x0 - 15, y + 32, name, 14, "bold", "end", font=MONO)
        w = ms / maxv * 560
        b += box(x0, y, w, 50, "", "#bbb" if dup else "#555", rx=4)
        b += text(x0 + w + 10, y + 22, f"{ms} ms", 15, "bold")
        b += text(x0 + w + 10, y + 42, t(f"{dup} duplicadas", f"{dup:,} duplicates"), 13, fill="#333")
    b += text(500, 365, t("Mais rápido E correto só com SKIP LOCKED (6× mais rápido que FOR UPDATE).",
                         "Faster AND correct only with SKIP LOCKED (6× faster than FOR UPDATE)."), 14, anchor="middle", italic=True)
    svg("lab_results", W, H, b)


# ---------- timeline lanes in the dashboard ----------
def lanes():
    W, H = 1000, 400
    b = text(500, 30, t("Como o painel distribui jobs em faixas (slots)", "How the dashboard spreads jobs across lanes (slots)"), 18, "bold", "middle")
    jobs = [(0, 300, "j1"), (40, 160, "j2"), (180, 420, "j3"), (320, 560, "j4"), (60, 250, "j5"), (440, 600, "j6")]
    x0, sc = 120, 1.3
    lane_end = []
    placed = []
    for s, e, n in sorted(jobs):
        for i, end in enumerate(lane_end):
            if end <= s:
                lane_end[i] = e
                placed.append((i, s, e, n))
                break
        else:
            lane_end.append(e)
            placed.append((len(lane_end) - 1, s, e, n))
    for i in range(len(lane_end)):
        b += text(20, 90 + i * 60, t(f"faixa {i+1}", f"lane {i+1}"), 14, "bold", fill="#444")
    for i, s, e, n in placed:
        b += box(x0 + s * sc, 62 + i * 60, (e - s) * sc - 3, 42, n, "#ddd")
    b += arrow(x0, 260, x0 + 800, 260)
    b += text(x0 + 400, 285, t("tempo", "time"), 13, anchor="middle", fill="#444")
    b += text(40, 330, t("Regra: cada job vai para a primeira faixa que já está livre quando ele começa.",
                      "Rule: each job goes to the first lane that is already free when it starts."), 14)
    b += text(40, 358, t("O número de faixas de um worker = quantos jobs ele rodou ao mesmo tempo (nunca passa da concorrência).",
                      "A worker's number of lanes = how many jobs it ran at the same time (never above the concurrency)."), 14)
    svg("lanes", W, H, b)


# ---------- TS vs Go concurrency map ----------
def ts_vs_go():
    W, H = 1000, 520
    b = text(500, 32, t("Mapa mental: do TypeScript para o Go", "Mental map: from TypeScript to Go"), 19, "bold", "middle")
    rows = [
        ("Promise / async fn", "goroutine:  go f()"),
        ("await Promise.all([...])", "sync.WaitGroup  /  errgroup"),
        ("AbortController / signal", "context.Context  /  ctx.Done()"),
        ("try { } catch (e) { }", "if err != nil { return err }"),
        ("finally { }", "defer"),
        (t("EventEmitter / fila em memória", "EventEmitter / in-memory queue"), "channel  (chan T)"),
        ("Promise.race([...])", "select { case ... }"),
        ("process.on('uncaughtException')", t("recover() dentro de defer", "recover() inside defer")),
        (t("interface (estrutural)", "interface (structural)"), t("interface (estrutural, implícita)", "interface (structural, implicit)")),
    ]
    b += text(260, 75, "TypeScript", 15, "bold", "middle", "#444")
    b += text(740, 75, "Go", 15, "bold", "middle", "#444")
    y = 92
    for ts, go in rows:
        b += box(40, y, 440, 38, ts, "white", size=13, font=MONO)
        b += arrow(486, y + 19, 514, y + 19)
        b += box(520, y, 440, 38, go, "#eee", size=13, font=MONO)
        y += 46
    svg("ts_vs_go", W, H, b)


for fn in (migrate_race, claim_strategies, deadlock, semaphore, shutdown, lab_results, lanes, ts_vs_go):
    fn()
print("svgs written to", out)


def cover():
    W, H = 1600, 2560
    b = f'<rect width="{W}" height="{H}" fill="#111"/>'
    for i in range(10):
        y = 1050 + i * 70
        fill = "#eee" if i < 7 else "#111"
        b += f'<rect x="{300 + i*100}" y="1180" width="80" height="140" rx="10" fill="{fill}" stroke="#eee" stroke-width="5"/>'
    for i, w in enumerate([900, 620, 760, 480, 820]):
        b += f'<rect x="300" y="{1450 + i*70}" width="{w}" height="40" rx="8" fill="#555"/>'
    b += text(300, 520, "runner", 220, "bold", fill="#fff")
    b += text(300, 650, t("Guia de estudo", "Study guide"), 90, fill="#ddd")
    b += text(300, 780, t("Filas, concorrência e Postgres", "Queues, concurrency and Postgres"), 60, fill="#aaa")
    b += text(300, 860, t("construindo um job runner em Go", "building a job runner in Go"), 60, fill="#aaa")
    b += text(300, 2300, t("Fases 0 e 1 · painel temporário", "Phases 0 and 1 · temporary dashboard"), 48, fill="#888")
    b += text(300, 2380, t("dezembro de 2026", "December 2026"), 48, fill="#888")
    (out / "cover.svg").write_text(
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}">{b}</svg>')


cover()
