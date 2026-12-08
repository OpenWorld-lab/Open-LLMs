<p align="center"><img src="https://raw.githubusercontent.com/OpenWorld-lab/Open-Build/main/brand/logo.png" width="96" alt="Open World"></p>

<h1 align="center">Open-LLMs</h1>
<p align="center"><b>IAs no seu PC, só com o processador e a RAM.</b><br>Escolha no menu, baixe e converse. Sem placa de vídeo, sem conta, sem nuvem.</p>

---

O Open-LLMs baixa modelos de IA e roda no seu computador. Dois pontos fazem a diferença:

- **Feito para CPU.** Ele vê quanta RAM o seu PC tem e mostra, para cada IA, se ela cabe ou não.
- **Motor próprio.** Escrito do zero em Go e assembly, sem copiar o llama.cpp. Por enquanto roda o Gemma 4 12B. As outras IAs usam o [llama.cpp](https://github.com/ggml-org/llama.cpp) até o nosso motor chegar nelas.

## A interface

Rode `open-llms` sem nada e abre a interface no terminal. Na tela inicial, é só escrever: a IA escolhida é baixada (na primeira vez), carregada e já responde.

```
 ██████╗ ██████╗ ███████╗███╗   ██╗      ██╗     ██╗     ███╗   ███╗███████╗
██╔═══██╗██╔══██╗██╔════╝████╗  ██║      ██║     ██║     ████╗ ████║██╔════╝
██║   ██║██████╔╝█████╗  ██╔██╗ ██║█████╗██║     ██║     ██╔████╔██║███████╗
██║   ██║██╔═══╝ ██╔══╝  ██║╚██╗██║╚════╝██║     ██║     ██║╚██╔╝██║╚════██║
╚██████╔╝██║     ███████╗██║ ╚████║      ███████╗███████╗██║ ╚═╝ ██║███████║
 ╚═════╝ ╚═╝     ╚══════╝╚═╝  ╚═══╝      ╚══════╝╚══════╝╚═╝     ╚═╝╚══════╝
                IA no seu PC, só com o processador e a RAM

     ▌  Pergunte qualquer coisa…
     ▌
     ▌  Gemma 4 12B · baixa 7 GB na primeira mensagem
     ▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
                      enter enviar  ctrl+p trocar IA  ctrl+k comandos

                       ● Dica  Esc para a resposta no meio.
```

Na conversa, as mensagens ficam à esquerda e um painel à direita mostra a IA em uso, quanto da memória da conversa já foi usada, a velocidade e a máquina:

```
  ┃  Explica o que é RAM em uma frase.                │  ◯ Open-LLMs
                                                      │
    A RAM é a memória de curto prazo do computador.   │  IA
                                                      │  Gemma 4 12B
    ▣ Gemma 4 12B · 2,1 tok/s · 14 tokens · 7,2 s     │  llama.cpp b13081
                                                      │
                                                      │  Contexto
                                                      │  1.234 de 8.192 tokens
                                                      │  ████░░░░░░░░░░░░░░░ 15%
  ┃ Pergunte qualquer coisa…                          │
  ┃ Gemma 4 12B · llama.cpp b13081                    │  API
            ctrl+p trocar IA  ctrl+n nova  ctrl+k ... │  http://127.0.0.1:8080
```

O **Ctrl+P** abre o seletor de IA por cima da tela, com busca. Cada IA tem uma bolinha: verde se cabe na sua RAM, amarela se fica apertado, vermelha se não cabe. ✓ = já baixada.

| Tecla | O que faz |
| --- | --- |
| `Enter` | enviar (se nenhuma IA estiver carregada, carrega e envia) |
| `Ctrl+P` | escolher a IA (digite para buscar) |
| `Ctrl+K` | lista de comandos |
| `Ctrl+J` | pular linha na mensagem |
| `Esc` | parar a resposta no meio |
| `Ctrl+N` | conversa nova |
| `Ctrl+O` | abrir a interface web no navegador |
| `Ctrl+E` | Gemma 4 12B: trocar entre o llama.cpp e o motor Open-LLMs |
| `Ctrl+D` | no seletor: apagar a IA do disco |
| `PgUp` `PgDn` | rolar a conversa |
| `Ctrl+C` | sair |

O Open-LLMs lembra a última IA usada. Enquanto uma IA está carregada pelo llama.cpp, ela também fica disponível como API compatível com a da OpenAI em `http://127.0.0.1:8080`.

## Comandos

| Comando | O que faz |
| --- | --- |
| `open-llms` | Abre a interface |
| `open-llms list` | Lista as IAs e mostra quais cabem neste PC |
| `open-llms pull <id>` | Só baixa a IA |
| `open-llms run <id>` | Baixa, se precisar, e abre o chat |
| `open-llms serve <id>` | Interface web e API em `http://localhost:8080` |
| `open-llms motor gemma4-12b` | Chat no motor próprio (experimental) |
| `open-llms info` | Mostra CPU, RAM e disco detectados |

Tudo fica em `~/.open-llms`. Para usar outra pasta, defina a variável `OPEN_LLMS_HOME`.

## As IAs

| Família | Modelos | Projeto |
| --- | --- | --- |
| Gemma 4 (Google) | 12B, 12B Q3, E4B, E2B | [Open-Gemma4](https://github.com/OpenWorld-lab/Open-Gemma4) |
| Qwen3 (Alibaba) | 8B, 4B, 1.7B, 0.6B | [Open-Qwen3](https://github.com/OpenWorld-lab/Open-Qwen3) |
| Llama (Meta) | 3.1 8B, 3.2 3B, 3.2 1B | [Open-Llama](https://github.com/OpenWorld-lab/Open-Llama) |
| Phi-4 (Microsoft) | mini, mini Q6 | [Open-Phi4](https://github.com/OpenWorld-lab/Open-Phi4) |

Cada família também tem o próprio repositório, com um script de uma linha para quem quer só aquela IA.

## O motor próprio

Medido num i5-13420H com 16 GB, só na CPU, com o Gemma 4 12B (Q4_0, 7 GB):

| | llama.cpp b13081 | Motor Open-LLMs |
| --- | --- | --- |
| Geração | 2,11 tokens/s | 1,78 tokens/s (84%) |
| Leitura do prompt | 20 tokens/s | 2,3 tokens/s |

As respostas saem iguais às do llama.cpp, token por token, com amostragem gulosa. O que já está pronto:

- leitor de GGUF;
- tokenizador do Gemma 4;
- atenção deslizante e global;
- kernels AVX2 em assembly para Q4_0 e Q6_K;
- divisão de trabalho entre núcleos rápidos e lentos.

O que falta:

- ler o prompt em lote (é por isso que a leitura ainda é lenta);
- MTP (adivinhar vários tokens de uma vez);
- kernels NEON para ARM;
- outras arquiteturas: Qwen3, Llama e Phi.

Por que a geração não passa muito disso: na CPU, a cada token o PC lê o modelo inteiro da RAM. Com 7 GB por token, a velocidade da memória é o teto. Para passar dele, é preciso ler menos bytes por token, e esse é o próximo passo.

## Instalar

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/install.ps1 | iex
```

**Linux e Mac**:

```bash
curl -fsSL https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/install.sh | bash
```

Depois, abra um terminal novo e digite `open-llms`. Se preferir, baixe o executável direto na página de [releases](https://github.com/OpenWorld-lab/Open-LLMs/releases/latest).

## Compilar

Para compilar você mesmo, use o [Go](https://go.dev/dl/) 1.27 ou mais novo:

```bash
git clone https://github.com/OpenWorld-lab/Open-LLMs.git
cd Open-LLMs
go build ./cmd/open-llms
```

Testes: `go test ./...`

## Licença

Código aberto, sob a licença **MIT** ou a **Apache 2.0**, à sua escolha ([LICENSE-MIT](LICENSE-MIT), [LICENSE-APACHE](LICENSE-APACHE)). Cada IA tem a licença do seu fabricante, e o llama.cpp é MIT.

Parte do **Open World — your universe, open source**.
