import sys, pefile, capstone

# usage: dis.py <pe> <export-or-0xRVA-or-0xVA> [count]
path, target = sys.argv[1], sys.argv[2]
count = int(sys.argv[3]) if len(sys.argv) > 3 else 60
pe = pefile.PE(path, fast_load=True)
pe.parse_data_directories(directories=[pefile.DIRECTORY_ENTRY["IMAGE_DIRECTORY_ENTRY_EXPORT"]])
base = pe.OPTIONAL_HEADER.ImageBase
exports = {}
if hasattr(pe, "DIRECTORY_ENTRY_EXPORT"):
    exports = {e.name.decode(): e.address for e in pe.DIRECTORY_ENTRY_EXPORT.symbols if e.name}
by_rva = {v: k for k, v in exports.items()}
if target.startswith("0x"):
    rva = int(target, 16)
    if rva >= base:
        rva -= base
else:
    rva = exports[target]
data = pe.get_memory_mapped_image()
md = capstone.Cs(capstone.CS_ARCH_X86, capstone.CS_MODE_32)
for n, ins in enumerate(md.disasm(data[rva:rva + 8192], base + rva)):
    note = ""
    if ins.mnemonic in ("call", "jmp") and ins.op_str.startswith("0x"):
        note = "  ; " + by_rva.get(int(ins.op_str, 16) - base, "")
    print(f"{ins.address:08x}  {ins.mnemonic:6} {ins.op_str}{note}")
    if n + 1 >= count:
        break
