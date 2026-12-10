package memory

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A memoria automatica: depois de responder, a propria IA le a mensagem da
// pessoa e diz se ela contou algo sobre si que vale lembrar nas proximas
// conversas (nome, trabalho, projetos, preferencias). So roda quando a
// mensagem parece falar da pessoa, para nao gastar o processador a toa.

// cues sao pedacos de frase de quem fala de si.
var cues = []string{
	"eu ", "meu ", "minha ", "meus ", "minhas ", "me chamo", "sou ", "moro ",
	"trabalho ", "estudo ", "prefiro ", "gosto ", "nao gosto", "não gosto", "uso ", "tenho ",
	"i'm ", "i am ", "my ", "i live", "i work", "i prefer", "i like", "i use",
}

// Worth diz se vale perguntar para a IA o que guardar desta mensagem.
func Worth(msg string) bool {
	n := utf8.RuneCountInString(msg)
	if n < 8 || n > 1500 { // muito curta, ou um texto colado
		return false
	}
	low := " " + strings.ToLower(strings.Join(strings.Fields(msg), " ")) + " "
	for _, c := range cues {
		if strings.Contains(low, " "+c) {
			return true
		}
	}
	return false
}

// ExtractPrompt e o pedido para a IA tirar os fatos da mensagem. Os
// exemplos fazem ate as IAs pequenas responderem no formato certo.
func ExtractPrompt(msg string, known []string) string {
	var sb strings.Builder
	sb.WriteString("Tire da mensagem abaixo o que vale lembrar sobre a pessoa que escreveu (nome, cidade, trabalho, estudos, projetos, linguagens, preferencias). ")
	sb.WriteString("Um fato por linha, comecando com \"- \". Se nao tiver nenhum, escreva NADA.\n\n")
	sb.WriteString("Exemplo\nMensagem: Sou a Ana, sou professora em Curitiba. Como faco um bolo?\nFatos:\n- Se chama Ana\n- E professora\n- Mora em Curitiba\n\n")
	sb.WriteString("Exemplo\nMensagem: Como faco um loop em Go?\nFatos:\nNADA\n\n")
	if len(known) > 0 {
		sb.WriteString("Ja anotado (nao repita):\n")
		for _, f := range known {
			sb.WriteString("- " + f + "\n")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("Mensagem: " + strings.Join(strings.Fields(msg), " ") + "\nFatos:")
	return sb.String()
}

// verbs sao as palavras que a IA usa para montar o fato; nao contam como
// prova de que o fato saiu da mensagem.
var verbs = map[string]bool{
	"se": true, "chama": true, "nome": true, "mora": true, "moro": true, "trabalha": true, "trabalho": true,
	"estuda": true, "estudo": true, "prefere": true, "prefiro": true, "gosta": true, "gosto": true,
	"usa": true, "uso": true, "tem": true, "tenho": true, "com": true, "como": true, "para": true,
	"pessoa": true, "ela": true, "ele": true, "sua": true, "seu": true, "the": true, "and": true,
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// grounded diz se o fato veio mesmo da mensagem: alguma palavra dele (que
// nao seja so o verbo) tem que estar la. Assim a IA nao guarda o exemplo do
// pedido nem algo que ela inventou.
func grounded(fact, msg string) bool {
	in := map[string]bool{}
	for _, w := range words(msg) {
		in[w] = true
	}
	for _, w := range words(fact) {
		if utf8.RuneCountInString(w) >= 3 && !verbs[w] && in[w] {
			return true
		}
	}
	return false
}

// ParseFacts tira os fatos da resposta da IA (no maximo 3, so os que estao
// na mensagem, sem os repetidos).
func ParseFacts(out, msg string, known []string) []string {
	var facts []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "- ") && !strings.HasPrefix(l, "* ") {
			continue
		}
		f := third(clean(strings.Trim(l[2:], " \"'")))
		n := utf8.RuneCountInString(f)
		if n < 4 || n > 160 || strings.EqualFold(f, "nada") || !grounded(f, msg) {
			continue
		}
		dup := false
		for _, k := range append(append([]string{}, known...), facts...) {
			if strings.EqualFold(k, f) {
				dup = true
			}
		}
		if !dup {
			facts = append(facts, f)
		}
		if len(facts) == 3 {
			break
		}
	}
	return facts
}

// first troca o comeco em primeira pessoa ("Moro em Recife") pela terceira
// ("Mora em Recife"), que e como a memoria fala da pessoa.
var first = [][2]string{
	{"me chamo ", "Se chama "}, {"meu nome é ", "Se chama "}, {"meu nome e ", "Se chama "},
	{"sou ", "É "}, {"moro ", "Mora "}, {"trabalho ", "Trabalha "}, {"estudo ", "Estuda "},
	{"prefiro ", "Prefere "}, {"gosto ", "Gosta "}, {"uso ", "Usa "}, {"tenho ", "Tem "},
	{"programo ", "Programa "}, {"faço ", "Faz "}, {"faco ", "Faz "},
}

func third(f string) string {
	low := strings.ToLower(f)
	for _, p := range first {
		if strings.HasPrefix(low, p[0]) {
			return p[1] + f[len(p[0]):]
		}
	}
	return f
}
