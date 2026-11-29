"""Update the supported FEAR Online launchers with faster file verification.

Run with Python on Windows after installing pefile and keystone-engine.
Close the launcher first. Pass the installation folder containing Launcher.exe.
Each original is backed up next to the executable for rollback.
Pass --cache-dll with the tested x86 helper to enable repeat-scan caching.
Pass --auto-start on the fast checksum cache build to launch the game when ready.
"""

import argparse
import ctypes
import hashlib
import os
import struct
import tempfile
from contextlib import ExitStack
from pathlib import Path
from uuid import uuid4

import pefile
from keystone import KS_ARCH_X86, KS_MODE_32, Ks


SUPPORTED_SHA256 = {
    "e186945d216db3fc9a0f4b8ebd77d03d56da00aeda266b173ceafac32b76aa62",
    "c41945d304be078a3166a43278fb2e47b0105a171be4569064e5bcc0eb9fb76a",
}
PATCHED_SHA256 = {
    "b30d2066aa192825afd01febf37a2fa55eee14855aae914f5cbaf91a4a6a30c5",
    "616d7d513aa34882b05df8889ea089bf7086dd8424c5bf526fdca1eebfb635c1",
}

IMAGE_BASE = 0x400000
READ_LOOP = 0x49C83F
BUFFERED_LOOP = 0x4A2058
ORIGINAL_INIT = bytes.fromhex("c7 85 b8 fb ff ff 00 00 00 00")
CACHE_DLL = "FearLauncherChecks.dll"
CACHE_DLL_SHA256 = "7c46dc5a657a7824fe2294a4328ef4974b199047ece08976975b01eb45dc9e2a"
CACHE_SHA256 = {
    "f9faed659e3e40853b6e373aa31b51736e655078d901dde20e587adaf4094999",
    "4faf68333b8c6cfa47deb5d0c234ad9afdfc86f2ff69581684e919597826d84e",
}
FAST_CACHE_SHA256 = {
    "13667d9c6375d4cea832226ae50b7eb5025457bb9c0cb467ebb8f99365978fa3",
    "7928f38ba45427494de1f77507abf07f6817005d807a17c3e143d80dca37f24e",
}
AUTO_START_SHA256 = {
    "f44fcb407a34fc377778d449b21309e3033997d3bcf43454a4acc3ea0b232df8",
    "5cab41ede1cc6d297677842474370bcd838164d9f1a477162eba89e2b41d62b0",
}
CACHE_FIRST_SHA256 = {
    "ab16bdcbadb751532d7b255e8a65afada3f1b2121113c2ff0997e1f8a7c42e8c",
    "df3ef888d1b23e74d899f78260a04db76508925cb77507dbd891c84d5c2d73bf",
}
CACHE_FIRST_AUTO_START_SHA256 = {
    "89e102e31e89a604f76179906db1a442eb065a30e685ecbd82d0870884fd4224",
    "9568149b81c08b4694d542256e25e67990c77bd84ef31fc9d33e1bfdef3c9c51",
}
CACHE_SLOT_RVA = 0x320D3658

AUTO_START_CALLS = {
    0x485614: bytes.fromhex("e8 67 93 00 00"),  # Already up to date
    0x486B68: bytes.fromhex("e8 13 7e 00 00"),  # Patching succeeded
}
AUTO_START_CODE = 0x4A2500
AUTO_START_SLOT_RVA = CACHE_SLOT_RVA + 4
CACHE_FIRST_CODE = 0x4A2600
CACHE_CLEANUP_CODE = 0x4A2680

# The file is already open. A verified cache hit can use the stock formatter
# without acquiring a CryptoAPI context. Misses still run the buffered hash.
CACHE_FIRST_ASSEMBLY = """
    push 0
    lea eax, [ebp - 0x45c]
    push eax
    push dword ptr [ebp - 0x444]
    push 1
    call 0x4a2350
    mov dword ptr [ebp - 8], 0
    test eax, eax
    jz 0x49c7d0
    mov dword ptr [ebp - 0x40], 16
    mov dword ptr [ebp - 0x44c], 16
    mov ecx, 8
    jmp 0x49c9ac
"""

CACHE_CLEANUP_ASSEMBLY = """
    mov edx, dword ptr [ebp - 8]
    test edx, edx
    jz 0x49cad6
    push 0
    jmp 0x49cac5
"""

# Finish the original state change before posting the dialog's normal OK command.
# Its handler checks that Start is enabled again on the UI thread. The error and
# retry paths never call this trampoline.
AUTO_START_ASSEMBLY = f"""
        push dword ptr [esp + 4]
        call 0x48e980
        pushfd
        pushad
        call image_address
    image_address:
        pop edi
        sub edi, {AUTO_START_CODE - IMAGE_BASE + 16:#x}
        call 0x408490
        test eax, eax
        jz done
        mov esi, eax
        cmp byte ptr [esi + 0xea8], 1
        jne done
        cmp dword ptr [esi + 0x20], 0
        je done
        mov eax, dword ptr [esi + 0x464]
        test eax, eax
        jz done
        push eax
        call dword ptr [edi + 0xa3510]
        test eax, eax
        jz done
        xor eax, eax
        mov dl, 1
        lock cmpxchg byte ptr [edi + {AUTO_START_SLOT_RVA:#x}], dl
        jnz done
        push 0
        push 1
        push 0x111
        mov ecx, esi
        call 0x410430
        test eax, eax
        jnz done
        mov byte ptr [edi + {AUTO_START_SLOT_RVA:#x}], 0
    done:
        popad
        popfd
        ret 4
"""

# The thread gets the original scan-mode flag. Check Files and startup share
# the same worker, and the digest dispatcher is never required for a full scan.
CACHE_HOOKS = {
    0x48D0DE: (bytes.fromhex("6a006a046a00"), 0x4A2100, """
        push 0
        push 4
        movzx eax, byte ptr [ebp + 8]
        push eax
        jmp 0x48D0E4
    """),
    0x48CD73: (bytes.fromhex("e818b4f7ff"), 0x4A2140, """
        push ebx
        call cache_base
    cache_base:
        pop ebx
        sub ebx, 0xA2146
        cmp dword ptr [ebx + 0x320D3658], 0
        jne begin_scan
        lea eax, [ebx + 0xA2400]
        push 0xA00
        push 0
        push eax
        call dword ptr [ebx + 0xA3264]
        test eax, eax
        jz begin_scan
        lea ecx, [ebx + 0xA2440]
        push ecx
        push eax
        call dword ptr [ebx + 0xA32B8]
        mov dword ptr [ebx + 0x320D3658], eax
    begin_scan:
        pop ebx
        push dword ptr [ebp + 8]
        push 0
        push 0
        push 0
        call 0x4A2350
        call 0x408190
        jmp 0x48CD78
    """),
    0x48CD7F: (bytes.fromhex("33c05dc20400"), 0x4A2200, """
        push 0
        push 0
        push 0
        push 3
        call 0x4A2350
        xor eax, eax
        pop ebp
        ret 4
    """),
    0x49C83F: (bytes.fromhex("e9145800009090909090"), 0x4A2250, """
        push 0
        lea eax, [ebp - 0x45C]
        push eax
        push dword ptr [ebp - 0x444]
        push 1
        call 0x4A2350
        test eax, eax
        jz 0x4A2058
        mov dword ptr [ebp - 0x40], 16
        mov dword ptr [ebp - 0x44C], 16
        mov ecx, 8
        jmp 0x49C9AC
    """),
    0x49C9A7: (bytes.fromhex("b908000000"), 0x4A22C0, """
        push 0
        lea eax, [ebp - 0x45C]
        push eax
        push dword ptr [ebp - 0x444]
        push 2
        call 0x4A2350
        mov ecx, 8
        jmp 0x49C9AC
    """),
}

# A missing or unsupported helper sends checks directly to the buffered MD5
# loop. The dispatcher preserves the stdcall stack contract on both paths.
CACHE_DISPATCH = """
        call dispatch_base
    dispatch_base:
        pop eax
        mov eax, dword ptr [eax + 0x32031303]
        test eax, eax
        jz unavailable
        jmp eax
    unavailable:
        xor eax, eax
        ret 16
"""

# The manifest's startup normalization sets three timestamps at once. A
# redundant SetFileTime changes the NTFS USN even if the expected write time
# is already present. Only this caller may skip that update. Downloads and
# the existing repair path keep their own timestamp handling.
NORMALIZE_CALL = 0x48B397
NORMALIZE_GUARD = 0x4A2480
NORMALIZE_ASSEMBLY = """
    push ebp
    mov ebp, esp
    sub esp, 8
    cmp dword ptr [ebp + 0x14], 0
    je update_timestamp
    lea eax, [ebp - 8]
    push eax
    push dword ptr [ebp + 8]
    call 0x49C2A0
    add esp, 8
    test al, al
    jz update_timestamp
    mov edx, dword ptr [ebp + 0x14]
    mov eax, dword ptr [edx]
    cmp eax, dword ptr [ebp - 8]
    jne update_timestamp
    mov eax, dword ptr [edx + 4]
    cmp eax, dword ptr [ebp - 4]
    jne update_timestamp
    mov eax, 1
    leave
    ret
update_timestamp:
    leave
    jmp 0x49C230
"""

# The stock function opens the file and creates the MD5 context before this
# loop. The existing continuations handle the final digest and all cleanup.
# EBP is the stock frame. EBX, ESI and EDI retain their incoming values.
# 0xA2060 is the RVA of module_address. The IAT slots are GetProcessHeap
# (0xA3100), HeapAlloc (0xA30FC), ReadFile (0xA3370), CryptHashData (0xA300C),
# and HeapFree (0xA30F8).
BUFFERED_ASSEMBLY = """
    push ebx
    push esi
    push edi
    call module_address
module_address:
    pop ebx
    sub ebx, 0xA2060
    call dword ptr [ebx + 0xA3100]
    test eax, eax
    jz original_loop
    mov esi, eax
    push 0x40000
    push 0
    push esi
    call dword ptr [ebx + 0xA30FC]
    test eax, eax
    jz original_loop
    mov edi, eax

read_chunk:
    push 0
    lea eax, [ebp - 0xC]
    push eax
    push 0x40000
    push edi
    push dword ptr [ebp - 0x444]
    call dword ptr [ebx + 0xA3370]
    test eax, eax
    jz read_failed
    cmp dword ptr [ebp - 0xC], 0
    je reached_eof

    push 0
    push dword ptr [ebp - 0xC]
    push edi
    push dword ptr [ebp - 4]
    call dword ptr [ebx + 0xA300C]
    test eax, eax
    jnz read_chunk

read_failed:
    push edi
    push 0
    push esi
    call dword ptr [ebx + 0xA30F8]
    pop edi
    pop esi
    pop ebx
    jmp 0x49C8FA

reached_eof:
    push edi
    push 0
    push esi
    call dword ptr [ebx + 0xA30F8]
    pop edi
    pop esi
    pop ebx
    jmp 0x49C924

original_loop:
    pop edi
    pop esi
    pop ebx
    mov dword ptr [ebp - 0x448], 0
    jmp 0x49C849
"""


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def patch_launcher(original):
    if sha256(original) not in SUPPORTED_SHA256:
        raise ValueError("Unsupported Launcher.exe build")

    image = pefile.PE(data=original)
    section = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".text")
    if image.OPTIONAL_HEADER.ImageBase != IMAGE_BASE:
        raise ValueError("Unexpected launcher image base")

    loop_rva = READ_LOOP - IMAGE_BASE
    buffer_rva = BUFFERED_LOOP - IMAGE_BASE
    entry = image.get_offset_from_rva(loop_rva)
    old_text_end = section.VirtualAddress + section.Misc_VirtualSize
    unused = section.PointerToRawData + buffer_rva - section.VirtualAddress
    assemble = Ks(KS_ARCH_X86, KS_MODE_32)
    buffered = assemble.asm(BUFFERED_ASSEMBLY, addr=BUFFERED_LOOP, as_bytes=True)[0]
    if (
        original[entry : entry + len(ORIGINAL_INIT)] != ORIGINAL_INIT
        or buffer_rva != old_text_end
        or old_text_end + len(buffered) > section.VirtualAddress + section.SizeOfRawData
        or any(original[unused : unused + len(buffered)])
    ):
        raise ValueError("Unexpected launcher code layout")

    patched = bytearray(original)
    jump = b"\xe9" + struct.pack("<i", BUFFERED_LOOP - READ_LOOP - 5)
    patched[entry : entry + len(ORIGINAL_INIT)] = jump.ljust(len(ORIGINAL_INIT), b"\x90")
    patched[unused : unused + len(buffered)] = buffered
    struct.pack_into(
        "<I", patched, section.get_field_absolute_offset("Misc_VirtualSize"),
        section.Misc_VirtualSize + len(buffered),
    )
    update_checksum(image, patched)
    if sha256(patched) not in PATCHED_SHA256:
        raise ValueError("Generated launcher differs from the tested update")
    return bytes(patched)


def update_checksum(image, patched):
    if image.OPTIONAL_HEADER.CheckSum:
        updated = pefile.PE(data=bytes(patched))
        struct.pack_into(
            "<I", patched, image.OPTIONAL_HEADER.get_field_absolute_offset("CheckSum"),
            updated.generate_checksum(),
        )


def patch_cache(buffered):
    if sha256(buffered) not in PATCHED_SHA256:
        raise ValueError("Unsupported buffered Launcher.exe build")
    image = pefile.PE(data=buffered)
    text = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".text")
    data = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".data")
    if data.VirtualAddress + data.Misc_VirtualSize != CACHE_SLOT_RVA:
        raise ValueError("Unexpected checksum cache storage layout")
    old_text_end = text.VirtualAddress + text.Misc_VirtualSize
    assemble = Ks(KS_ARCH_X86, KS_MODE_32)
    inserts = {
        0x4A2350: assemble.asm(CACHE_DISPATCH, addr=0x4A2350, as_bytes=True)[0],
        0x4A2400: (CACHE_DLL + "\0").encode("utf-16le"),
        0x4A2440: b"LauncherCheck\0",
    }

    patched = bytearray(buffered)
    for entry, (original, dest, assembly) in CACHE_HOOKS.items():
        offset = image.get_offset_from_rva(entry - IMAGE_BASE)
        if buffered[offset : offset + len(original)] != original:
            raise ValueError(f"Unexpected original instructions at {entry:x}")
        jump = b"\xe9" + struct.pack("<i", dest - entry - 5)
        patched[offset : offset + len(original)] = jump.ljust(len(original), b"\x90")
        inserts[dest] = assemble.asm(assembly, addr=dest, as_bytes=True)[0]

    end = old_text_end
    for address, code in sorted(inserts.items()):
        rva = address - IMAGE_BASE
        offset = text.PointerToRawData + rva - text.VirtualAddress
        if rva < end or rva + len(code) > text.VirtualAddress + text.SizeOfRawData:
            raise ValueError("Cache routines overlap launcher code")
        if any(buffered[offset : offset + len(code)]):
            raise ValueError("Cache routines would overwrite launcher data")
        patched[offset : offset + len(code)] = code
        end = rva + len(code)
    struct.pack_into("<I", patched, text.get_field_absolute_offset("Misc_VirtualSize"), end - text.VirtualAddress)
    struct.pack_into("<I", patched, data.get_field_absolute_offset("Misc_VirtualSize"), data.Misc_VirtualSize + 4)
    update_checksum(image, patched)
    if sha256(patched) not in CACHE_SHA256:
        raise ValueError("Generated launcher differs from the tested cache update")
    return bytes(patched)


def patch_timestamp_normalization(cached):
    if sha256(cached) not in CACHE_SHA256:
        raise ValueError("Unsupported checksum cache Launcher.exe build")
    image = pefile.PE(data=cached)
    text = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".text")
    assembler = Ks(KS_ARCH_X86, KS_MODE_32)
    guard = assembler.asm(NORMALIZE_ASSEMBLY, addr=NORMALIZE_GUARD, as_bytes=True)[0]
    rva = NORMALIZE_GUARD - IMAGE_BASE
    start = text.PointerToRawData + rva - text.VirtualAddress
    original = image.get_offset_from_rva(NORMALIZE_CALL - IMAGE_BASE)
    if (
        cached[original : original + 5] != bytes.fromhex("e8 94 0e 01 00")
        or rva < text.VirtualAddress + text.Misc_VirtualSize
        or rva + len(guard) > text.VirtualAddress + text.SizeOfRawData
        or any(cached[start : start + len(guard)])
    ):
        raise ValueError("Unexpected manifest timestamp code layout")

    patched = bytearray(cached)
    call = b"\xe8" + struct.pack("<i", NORMALIZE_GUARD - NORMALIZE_CALL - 5)
    patched[original : original + 5] = call
    patched[start : start + len(guard)] = guard
    struct.pack_into("<I", patched, text.get_field_absolute_offset("Misc_VirtualSize"),
                     rva + len(guard) - text.VirtualAddress)
    update_checksum(image, patched)
    if sha256(patched) not in FAST_CACHE_SHA256:
        raise ValueError("Generated launcher differs from the tested timestamp update")
    return bytes(patched)


def patch_auto_start(original):
    digest = sha256(original)
    if digest not in FAST_CACHE_SHA256 | CACHE_FIRST_SHA256:
        raise ValueError("Auto-start requires the supported fast checksum cache update")
    image = pefile.PE(data=original)
    text = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".text")
    data = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".data")
    rva = AUTO_START_CODE - IMAGE_BASE
    start = text.PointerToRawData + rva - text.VirtualAddress
    assembler = Ks(KS_ARCH_X86, KS_MODE_32)
    trampoline = assembler.asm(AUTO_START_ASSEMBLY, addr=AUTO_START_CODE, as_bytes=True)[0]
    if (
        image.OPTIONAL_HEADER.ImageBase != IMAGE_BASE
        or data.VirtualAddress + data.Misc_VirtualSize != AUTO_START_SLOT_RVA
        or (digest in FAST_CACHE_SHA256 and rva < text.VirtualAddress + text.Misc_VirtualSize)
        or rva + len(trampoline) > text.VirtualAddress + text.SizeOfRawData
        or any(original[start : start + len(trampoline)])
        or trampoline[11:17] != bytes.fromhex("e8 00 00 00 00 5f")
    ):
        raise ValueError("Unexpected launcher auto-start layout")

    patched = bytearray(original)
    for address, expected in AUTO_START_CALLS.items():
        offset = image.get_offset_from_rva(address - IMAGE_BASE)
        if original[offset : offset + len(expected)] != expected:
            raise ValueError(f"Unexpected completion call at {address:x}")
        patched[offset : offset + 5] = b"\xe8" + struct.pack("<i", AUTO_START_CODE - address - 5)
    patched[start : start + len(trampoline)] = trampoline
    struct.pack_into("<I", patched, text.get_field_absolute_offset("Misc_VirtualSize"),
                     max(text.Misc_VirtualSize, rva + len(trampoline) - text.VirtualAddress))
    struct.pack_into("<I", patched, data.get_field_absolute_offset("Misc_VirtualSize"),
                     data.Misc_VirtualSize + 4)
    update_checksum(image, patched)
    if sha256(patched) not in AUTO_START_SHA256 | CACHE_FIRST_AUTO_START_SHA256:
        raise ValueError("Generated launcher differs from the tested auto-start update")
    return bytes(patched)


def patch_cache_first(original):
    if sha256(original) not in FAST_CACHE_SHA256 | AUTO_START_SHA256:
        raise ValueError("Unsupported checksum cache Launcher.exe build")
    image = pefile.PE(data=original)
    text = next(part for part in image.sections if part.Name.rstrip(b"\x00") == b".text")
    assembler = Ks(KS_ARCH_X86, KS_MODE_32)
    patched = bytearray(original)
    code_end = text.VirtualAddress + text.Misc_VirtualSize
    for address, assembly in (
        (CACHE_FIRST_CODE, CACHE_FIRST_ASSEMBLY),
        (CACHE_CLEANUP_CODE, CACHE_CLEANUP_ASSEMBLY),
    ):
        rva = address - IMAGE_BASE
        start = text.PointerToRawData + rva - text.VirtualAddress
        code = assembler.asm(assembly, addr=address, as_bytes=True)[0]
        if (rva < code_end or rva + len(code) > text.VirtualAddress + text.SizeOfRawData
                or any(original[start : start + len(code)])):
            raise ValueError("Unexpected checksum cache code layout")
        patched[start : start + len(code)] = code
        code_end = rva + len(code)

    for address, expected, target in (
        (0x49C7C9, bytes.fromhex("c745f800000000"), CACHE_FIRST_CODE),
        (0x49C83F, bytes.fromhex("e90c5a0000"), BUFFERED_LOOP),
        (0x49CAC0, bytes.fromhex("6a008b55f8"), CACHE_CLEANUP_CODE),
    ):
        start = image.get_offset_from_rva(address - IMAGE_BASE)
        if original[start : start + len(expected)] != expected:
            raise ValueError(f"Unexpected checksum instructions at {address:x}")
        jump = b"\xe9" + struct.pack("<i", target - address - 5)
        patched[start : start + len(expected)] = jump.ljust(len(expected), b"\x90")

    struct.pack_into("<I", patched, text.get_field_absolute_offset("Misc_VirtualSize"),
                     code_end - text.VirtualAddress)
    update_checksum(image, patched)
    if sha256(patched) not in CACHE_FIRST_SHA256 | CACHE_FIRST_AUTO_START_SHA256:
        raise ValueError("Generated launcher differs from the tested cache lookup update")
    return bytes(patched)


def replace_file(target, source, backup=None):
    replace = ctypes.WinDLL("kernel32", use_last_error=True).ReplaceFileW
    replace.argtypes = [ctypes.c_wchar_p] * 3 + [ctypes.c_ulong, ctypes.c_void_p, ctypes.c_void_p]
    replace.restype = ctypes.c_int
    if not replace(str(target), str(source), str(backup) if backup else None, 0, None, None):
        raise ctypes.WinError(ctypes.get_last_error())


def install_updates(game_dir, cache_dll=None, auto_start=False):
    targets = [game_dir / "Launcher.exe"]
    cached = game_dir / "LauncherData" / "Temp" / "Launcher.exe"
    if cached.is_file():
        targets.append(cached)

    requested = {}
    if cache_dll is not None:
        helper = cache_dll.read_bytes()
        if sha256(helper) != CACHE_DLL_SHA256:
            raise ValueError("The checksum cache helper differs from the tested build")
        for target in targets:
            installed_helper = target.with_name(CACHE_DLL)
            before = installed_helper.read_bytes() if installed_helper.is_file() else None
            requested[installed_helper] = (before, helper)
    for target in targets:
        original = target.read_bytes()
        digest = sha256(original)
        source = original
        cached_builds = (CACHE_SHA256 | FAST_CACHE_SHA256 | AUTO_START_SHA256
                         | CACHE_FIRST_SHA256 | CACHE_FIRST_AUTO_START_SHA256)
        try:
            if digest not in cached_builds | SUPPORTED_SHA256 | PATCHED_SHA256:
                # Editing the Windows elevation manifest can leave a supported
                # launcher with a different PE checksum. Accept only an exact
                # supported build after recalculating that field.
                normalized = bytearray(original)
                update_checksum(pefile.PE(data=original), normalized)
                if sha256(normalized) in cached_builds | SUPPORTED_SHA256 | PATCHED_SHA256:
                    source = bytes(normalized)
                    digest = sha256(source)
            if digest in cached_builds - CACHE_SHA256 or (
                cache_dll is None and digest in CACHE_SHA256 | PATCHED_SHA256
            ):
                updated = source
            elif digest in CACHE_SHA256:
                updated = patch_timestamp_normalization(source)
            else:
                buffered = source if digest in PATCHED_SHA256 else patch_launcher(source)
                updated = patch_timestamp_normalization(patch_cache(buffered)) if cache_dll else buffered
            if auto_start and sha256(updated) not in AUTO_START_SHA256 | CACHE_FIRST_AUTO_START_SHA256:
                updated = patch_auto_start(updated)
            if sha256(updated) in FAST_CACHE_SHA256 | AUTO_START_SHA256:
                updated = patch_cache_first(updated)
        except (ValueError, pefile.PEFormatError) as error:
            raise ValueError(f"{target}: {error}") from error
        requested[target] = (original, updated)

    with ExitStack() as cleanup:
        staged = []
        for target, (original, patched) in requested.items():
            if original == patched:
                print(f"Already updated {target}")
                continue

            with tempfile.NamedTemporaryFile(
                dir=target.parent, prefix="Launcher.check-", delete=False,
            ) as stream:
                stage = Path(stream.name)
                cleanup.callback(stage.unlink, missing_ok=True)
                stream.write(patched)
                stream.flush()
                os.fsync(stream.fileno())
            if stage.read_bytes() != patched:
                raise OSError(f"Could not verify staged update for {target}")
            backup = None
            if original is not None:
                update = "auto-start" if auto_start and target.name == "Launcher.exe" else "launcher-check"
                backup = target.with_name(f"{target.name}.pre-{update}-{uuid4().hex[:8]}.bak")
            staged.append((target, original, stage, patched, backup))

        completed = []
        try:
            for target, original, stage, patched, backup in staged:
                installed = target.read_bytes() if target.is_file() else None
                if installed != original:
                    raise OSError(f"Launcher changed while staging {target}")
                if backup:
                    replace_file(target, stage, backup)
                else:
                    stage.rename(target)
                completed.append((target, backup))
                if target.read_bytes() != patched or (backup and backup.read_bytes() != original):
                    raise OSError(f"Could not verify installed update for {target}")
        except OSError:
            for target, backup in reversed(completed):
                if backup:
                    replace_file(target, backup)
                else:
                    target.unlink()
            raise

        for target, backup in completed:
            print(f"Updated {target}")
            if backup:
                print(f"Backup {backup}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("game_dir", type=Path)
    parser.add_argument("--cache-dll", type=Path)
    parser.add_argument("--auto-start", action="store_true")
    arguments = parser.parse_args()
    install_updates(arguments.game_dir.resolve(strict=True), arguments.cache_dll, arguments.auto_start)
