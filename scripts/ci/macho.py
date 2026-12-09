"""Confere um executavel do Mac: formato Mach-O, a arquitetura e a assinatura.

No Mac com chip Apple o sistema so roda programa assinado (nem que seja a
assinatura local, ad-hoc); sem ela o app fecha na hora.
uso: python3 macho.py ARQUIVO arm64|x86_64
"""
import struct
import sys

CPU = {"arm64": 0x0100000C, "x86_64": 0x01000007}
LC_CODE_SIGNATURE = 0x1D

path, arch = sys.argv[1], sys.argv[2]
data = open(path, "rb").read()
magic, cpu, _sub, ftype, ncmds, _size, _flags = struct.unpack_from("<IiiIIII", data, 0)
assert magic == 0xFEEDFACF, f"{path}: nao e um executavel Mach-O de 64 bits"
assert cpu == CPU[arch], f"{path}: arquitetura errada ({cpu:#x})"
assert ftype == 2, f"{path}: nao e um executavel (tipo {ftype})"
off, signed = 32, False
for _ in range(ncmds):
    cmd, size = struct.unpack_from("<II", data, off)
    signed |= cmd == LC_CODE_SIGNATURE
    off += size
print(f"{path}: Mach-O {arch}, {'assinado' if signed else 'SEM assinatura'}")
sys.exit(0 if signed else 3)
