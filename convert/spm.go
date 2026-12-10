package convert

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
)

// spmPiece e uma palavra do tokenizer.model (SentencePiece), usado por
// Mistral (ate a v0.3), Gemma e Llama 2.
type spmPiece struct {
	Text  string
	Score float32
	Type  int32 // os mesmos numeros do GGUF: 1 normal, 2 desconhecida, 3 controle, 4 do usuario, 5 sem uso, 6 byte
}

// readSPM le as palavras do tokenizer.model. O arquivo e um protobuf
// (ModelProto); so o campo 1 (as palavras) interessa.
func readSPM(path string) ([]spmPiece, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []spmPiece
	err = pbFields(b, func(field int, wire int, v uint64, data []byte) error {
		if field != 1 || wire != 2 {
			return nil
		}
		p := spmPiece{Type: 1}
		err := pbFields(data, func(f int, w int, v uint64, d []byte) error {
			switch {
			case f == 1 && w == 2:
				p.Text = string(d)
			case f == 2 && w == 5:
				p.Score = math.Float32frombits(uint32(v))
			case f == 3 && w == 0:
				p.Type = int32(v)
			}
			return nil
		})
		out = append(out, p)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("tokenizer.model: %w", err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("tokenizer.model sem palavras")
	}
	return out, nil
}

// pbFields percorre os campos de uma mensagem protobuf.
func pbFields(b []byte, fn func(field, wire int, v uint64, data []byte) error) error {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return fmt.Errorf("protobuf quebrado")
		}
		b = b[n:]
		field, wire := int(tag>>3), int(tag&7)
		var v uint64
		var data []byte
		switch wire {
		case 0:
			v, n = binary.Uvarint(b)
			if n <= 0 {
				return fmt.Errorf("protobuf quebrado")
			}
			b = b[n:]
		case 1:
			if len(b) < 8 {
				return fmt.Errorf("protobuf quebrado")
			}
			v, b = binary.LittleEndian.Uint64(b), b[8:]
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || uint64(len(b)-n) < l {
				return fmt.Errorf("protobuf quebrado")
			}
			data, b = b[n:n+int(l)], b[n+int(l):]
		case 5:
			if len(b) < 4 {
				return fmt.Errorf("protobuf quebrado")
			}
			v, b = uint64(binary.LittleEndian.Uint32(b)), b[4:]
		default:
			return fmt.Errorf("protobuf com tipo %d", wire)
		}
		if err := fn(field, wire, v, data); err != nil {
			return err
		}
	}
	return nil
}
