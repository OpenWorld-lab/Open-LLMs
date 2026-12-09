package catalog

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// LocalDir e a subpasta de models com as IAs convertidas pelo usuario.
const LocalDir = "convertidas"

// LocalFamily e o nome do grupo dessas IAs no seletor.
const LocalFamily = "Suas IAs"

// arquiteturas que o motor proprio roda
var motorArchs = map[string]bool{"gemma4": true, "llama": true, "qwen2": true, "qwen3": true, "phi3": true, "nemotron_h": true}

// LoadLocal acrescenta a Models as IAs convertidas que estao em modelDir/convertidas.
func LoadLocal(modelDir string) {
	paths, _ := filepath.Glob(filepath.Join(modelDir, LocalDir, "*.gguf"))
	sort.Strings(paths)
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(p), ".gguf")
		if i := index(id); i >= 0 {
			if Models[i].Family == RemoteFamily {
				// voce mesmo publicou: usa o arquivo que ja esta aqui em vez de baixar de novo
				Models[i].File = filepath.ToSlash(filepath.Join(LocalDir, filepath.Base(p)))
			}
			continue
		}
		label, arch := id, ""
		if g, err := gguf.Open(p); err == nil {
			if n := g.String("general.name"); n != "" {
				label = n
			}
			arch = g.String("general.architecture")
			g.Close()
		} else {
			continue // arquivo quebrado ou pela metade
		}
		Models = append(Models, Model{
			ID: id, Family: LocalFamily, Label: label,
			File:   filepath.ToSlash(filepath.Join(LocalDir, filepath.Base(p))),
			SizeGB: float64(st.Size()) / (1 << 30),
			Strong: "Convertida por você a partir do Hugging Face.", OwnMotor: motorArchs[arch], Local: true,
		})
	}
}

// MotorArch diz se o motor proprio roda essa arquitetura.
func MotorArch(arch string) bool { return motorArchs[arch] }

func index(id string) int {
	for i, m := range Models {
		if m.ID == id {
			return i
		}
	}
	return -1
}
