#!/usr/bin/env python3
"""Apply the AMD patch to a pristine pinned create.rs and exercise its Rust decisions."""
import hashlib
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parent
PATCH = ROOT / 'patches/metal2vulkan/0010-amd-vulkan-compatibility.patch'
CREATE = Path('crates/metal2vulkan-runtime/src/device/create.rs')
SHA256 = '22ea9a9e128bfeda938eb02209cceedcb74acb3311383156b085ea3516763df1'


def check(pristine, work):
    original = pristine.read_bytes().replace(b'\r\n', b'\n')
    if hashlib.sha256(original).hexdigest() != SHA256:
        raise SystemExit('Expected pristine metal2vulkan@6adfad1 device/create.rs')
    source = work / CREATE
    source.parent.mkdir(parents=True)
    source.write_bytes(original)
    subprocess.run(['git', 'init', '-q'], cwd=work, check=True)
    for flags in (['--check'], [], ['--reverse', '--check']):
        subprocess.run(['git', 'apply', *flags, str(PATCH)], cwd=work, check=True)

    # Compile the patched functions and the actual create_on selection, not a
    # second implementation of the predicates. No loader or Vulkan SDK needed.
    text = source.read_text(encoding='utf-8')

    def section(start, end):
        at = text.index(start)
        return text[at:text.index(end, at)]

    functions = [section(f'pub(crate) fn {name}(', '\n}') + '\n}'
                 for name in ('generated_commands', 'graphics_pipeline_library')]
    selection = section('    let graphics_pipeline_library = ', '    if graphics_pipeline_library {')
    (work / 'decisions.rs').write_text('\n'.join(functions), encoding='utf-8')
    (work / 'selection.rs').write_text('{\n' + selection + '    graphics_pipeline_library\n}', encoding='utf-8')
    test = work / 'driver_policy.rs'
    test.write_bytes((ROOT / test.name).read_bytes())
    binary = work / ('policy.exe' if sys.platform == 'win32' else 'policy')
    subprocess.run(['rustc', '--edition=2021', '--test', test, '-o', binary], cwd=work, check=True)
    subprocess.run([binary], cwd=work, check=True)


if __name__ == '__main__':
    if len(sys.argv) != 2:
        raise SystemExit(f'usage: {sys.argv[0]} PRISTINE_CREATE_RS')
    with tempfile.TemporaryDirectory() as tmp:
        check(Path(sys.argv[1]), Path(tmp).resolve())
