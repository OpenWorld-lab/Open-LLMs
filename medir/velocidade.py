"""Mede a velocidade e a RAM de cada IA baixada no motor do Open-LLMs.

Uso:
    python medir/velocidade.py --open-llms caminho/open-llms.exe --pasta PASTA [--motor proprio|llama.cpp|os-dois] [--so id1,id2]

PASTA e a pasta de dados do Open-LLMs (OPEN_LLMS_HOME) com as IAs ja baixadas.
Use uma pasta so para medir: o motor roda com ela e nao toca na sua.

Para cada IA, liga um motor novo (assim a RAM e so dela) e mede:
- carregar: do pedido ate a primeira palavra, com a IA ainda fechada;
- primeira palavra: com a IA aberta e uma pergunta curta;
- leitura: palavras do pedido por segundo, com um texto de ~1.000 tokens;
- escrita: palavras da resposta por segundo, nas primeiras 200;
- RAM: o pico do processo do motor (so no motor proprio; o llama.cpp roda em outro processo).
"""
import argparse, ctypes, http.client, json, os, socket, subprocess, sys, time, urllib.request

CURTA = "Conte, em uns três parágrafos, a história de um farol numa ilha pequena."
TEXTO = (
    "O farol da ilha foi construído em 1887 para guiar os barcos de pesca que voltavam à noite. "
    "Durante décadas, uma família cuidou da lâmpada, limpando as lentes e anotando o tempo num caderno. "
    "Quando chegou a eletricidade, o trabalho mudou, mas o caderno continuou: ventos, chuvas, navios que passavam. "
) * 10
LONGA = TEXTO + "\n\nEm uma frase só: em que ano o farol foi construído?"
ESCRITA_MAX = 200


def livre():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


class PMC(ctypes.Structure):
    _fields_ = [("cb", ctypes.c_ulong), ("PageFaultCount", ctypes.c_ulong)] + [
        (n, ctypes.c_size_t)
        for n in ("PeakWorkingSetSize", "WorkingSetSize", "QuotaPeakPagedPoolUsage", "QuotaPagedPoolUsage",
                  "QuotaPeakNonPagedPoolUsage", "QuotaNonPagedPoolUsage", "PagefileUsage", "PeakPagefileUsage")
    ]


def pico_ram_gb(pid):
    if os.name != "nt":
        return None
    h = ctypes.windll.kernel32.OpenProcess(0x1000 | 0x0010, False, pid)
    if not h:
        return None
    try:
        c = PMC()
        c.cb = ctypes.sizeof(PMC)
        if not ctypes.windll.psapi.GetProcessMemoryInfo(h, ctypes.byref(c), c.cb):
            return None
        return c.PeakWorkingSetSize / 2**30
    finally:
        ctypes.windll.kernel32.CloseHandle(h)


def pedir(url, model, texto, motor, limite):
    """Manda uma mensagem e mede: (segundos ate a 1a palavra, palavras, segundos escrevendo, contexto, terminou).
    Ao chegar no limite, fecha a conexao: o motor para de escrever."""
    corpo = {"model": model, "stream": True, "messages": [{"role": "user", "content": texto}],
             "open_llms": {"motor": motor}}
    host, porta = url.split("//")[1].split(":")
    c = http.client.HTTPConnection(host, int(porta), timeout=1800)
    t0 = time.perf_counter()
    primeira = None
    n = 0
    contexto = None
    fim = False
    try:
        c.request("POST", "/v1/chat/completions", json.dumps(corpo), {"Content-Type": "application/json"})
        r = c.getresponse()
        while True:
            linha = r.readline()
            if not linha:
                break
            linha = linha.decode("utf-8", "replace").strip()
            if not linha.startswith("data:"):
                continue
            dado = linha[5:].strip()
            if dado == "[DONE]":
                fim = True
                break
            v = json.loads(dado)
            if "error" in v:
                raise RuntimeError(v["error"].get("message", v["error"]))
            x = v.get("open_llms") or {}
            if "contexto" in x:
                contexto = x["contexto"]
            d = (v.get("choices") or [{}])[0].get("delta") or {}
            if d.get("content") or d.get("reasoning_content"):
                agora = time.perf_counter()
                if primeira is None:
                    primeira = agora
                n += 1
                ultimo = agora
                if n >= limite:
                    break
    finally:
        if c.sock:
            try:
                c.sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
        c.close()
    if primeira is None:
        raise RuntimeError("a IA não respondeu nada")
    # o motor so solta a vez quando percebe a conexao fechada
    time.sleep(0.5)
    return primeira - t0, n, ultimo - primeira, contexto, fim


def medir(exe, pasta, model, motor):
    porta = livre()
    env = dict(os.environ, OPEN_LLMS_HOME=pasta, OPEN_LLMS_NO_UPDATE="1")
    log = open(os.path.join(pasta, f"medir-{model}-{motor}.log"), "w")
    p = subprocess.Popen([exe, "api", "--porta", str(porta)], env=env, stdout=log, stderr=subprocess.STDOUT)
    url = f"http://127.0.0.1:{porta}"
    try:
        for _ in range(60):
            try:
                urllib.request.urlopen(url + "/v1/models", timeout=2).read()
                break
            except Exception:
                time.sleep(0.5)
        r = {"ia": model, "motor": motor}
        carregar, _, _, _, _ = pedir(url, model, "Oi", motor, 1)
        r["carregar_s"] = round(carregar, 1)
        p1, n, escr, _, _ = pedir(url, model, CURTA, motor, ESCRITA_MAX)
        r["primeira_palavra_s"] = round(p1, 2)
        r["escrita_tok_s"] = round((n - 1) / escr, 1) if escr > 0 else None
        # a leitura: o texto longo sozinho, numa conversa nova
        pl, _, _, ctx, fim = pedir(url, model, LONGA, motor, 400)
        r["leitura_s"] = round(pl, 1)
        if ctx and fim:
            r["leitura_tok"] = ctx
        r["leitura_tok_s"] = round((ctx or len(LONGA) / 4) / pl, 1) if pl > 0 else None
        if motor == "proprio":
            g = pico_ram_gb(p.pid)
            r["ram_gb"] = round(g, 2) if g else None
        return r
    finally:
        p.terminate()
        try:
            p.wait(20)
        except subprocess.TimeoutExpired:
            p.kill()
        log.close()


def baixadas(exe, pasta):
    porta = livre()
    env = dict(os.environ, OPEN_LLMS_HOME=pasta, OPEN_LLMS_NO_UPDATE="1")
    p = subprocess.Popen([exe, "api", "--porta", str(porta)], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        for _ in range(60):
            try:
                d = json.load(urllib.request.urlopen(f"http://127.0.0.1:{porta}/v1/models", timeout=2))
                return [(m["id"], m["open_llms"]["motor_proprio"]) for m in d["data"] if m["open_llms"]["baixada"]]
            except Exception:
                time.sleep(0.5)
        raise RuntimeError("o motor não ligou")
    finally:
        p.terminate()
        p.wait(20)


def main():
    a = argparse.ArgumentParser()
    a.add_argument("--open-llms", required=True)
    a.add_argument("--pasta", required=True)
    a.add_argument("--motor", default="proprio", choices=["proprio", "llama.cpp", "os-dois"])
    a.add_argument("--so", default="")
    a.add_argument("--saida", default="")
    o = a.parse_args()
    so = [x for x in o.so.split(",") if x]
    motores = ["proprio", "llama.cpp"] if o.motor == "os-dois" else [o.motor]
    res = []
    for model, proprio in baixadas(o.open_llms, o.pasta):
        if so and model not in so:
            continue
        for motor in motores:
            if motor == "proprio" and not proprio:
                continue
            print(f"medindo {model} ({motor})…", file=sys.stderr, flush=True)
            try:
                r = medir(o.open_llms, o.pasta, model, motor)
            except Exception as e:
                r = {"ia": model, "motor": motor, "erro": str(e)}
            print(json.dumps(r, ensure_ascii=False), flush=True)
            res.append(r)
    if o.saida:
        json.dump(res, open(o.saida, "w", encoding="utf-8"), ensure_ascii=False, indent=1)


if __name__ == "__main__":
    main()