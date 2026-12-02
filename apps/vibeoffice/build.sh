#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

STAGE_DIR="$(mktemp -d)"
trap 'rm -rf "$STAGE_DIR"' EXIT

echo "Staging vibeoffice assets..."
cp -a . "$STAGE_DIR/"
rm -f "$STAGE_DIR/vibeoffice.zip" "$STAGE_DIR/build.sh" "$STAGE_DIR/.DS_Store"

python3 - "$STAGE_DIR" <<'PY'
import hashlib, os, re, subprocess, sys

root = sys.argv[1]
assets_dir = os.path.join(root, 'assets')
os.makedirs(assets_dir, exist_ok=True)

# Move i18n JSON catalogs into assets/i18n/ so they are cached as immutable assets
common_i18n = os.path.join(root, 'common', 'i18n')
assets_i18n = os.path.join(assets_dir, 'i18n')
if os.path.isdir(common_i18n):
    os.rename(common_i18n, assets_i18n)

# Rewrite document.currentScript lookups in the 3 scripts that use it so they work identically inside a single bundle
suite_js = os.path.join(root, 'common', 'suite.js')
with open(suite_js, 'r', encoding='utf-8') as f:
    s_src = f.read()
target_suite = "const BASE = new URL('..', document.currentScript.src).href;"
assert target_suite in s_src, 'expected BASE lookup in suite.js'
with open(suite_js, 'w', encoding='utf-8') as f:
    f.write(s_src.replace(target_suite, "const BASE = new URL('/webapps/vibeoffice/', location.href).href;", 1))

i18n_js = os.path.join(root, 'common', 'i18n.js')
with open(i18n_js, 'r', encoding='utf-8') as f:
    i_src = f.read()
target_i18n_here = "const here = doc && doc.currentScript && doc.currentScript.src;"
assert target_i18n_here in i_src and "'i18n/'" in i_src, 'expected i18n.js markers'
i_src = i_src.replace(target_i18n_here, "const here = new URL('/webapps/vibeoffice/common/i18n.js', location.href).href;", 1)
i_src = i_src.replace("'i18n/'", "'../assets/i18n/'", 1)
with open(i18n_js, 'w', encoding='utf-8') as f:
    f.write(i_src)

legacy_js = os.path.join(root, 'common', 'legacy', 'import.js')
with open(legacy_js, 'r', encoding='utf-8') as f:
    l_src = f.read()
target_legacy = "const here = typeof document !== 'undefined' && document.currentScript ? new URL('.', document.currentScript.src).href : '';"
assert target_legacy in l_src, 'expected legacy/import.js marker'
with open(legacy_js, 'w', encoding='utf-8') as f:
    f.write(l_src.replace(target_legacy, "const here = typeof location !== 'undefined' ? new URL('/webapps/vibeoffice/common/legacy/', location.href).href : '';", 1))

# Keep only the 2 tiny <head> pre-paint scripts separate; bundle all body scripts in exact original order
keep_head = ('look.js', 'lang.js')
script_re = re.compile(r'<script\s+src="([^"]+)"\s*></script>\s*\n?')

for app in ('quire', 'ledger', 'lectern'):
    html_path = os.path.join(root, app, 'index.html')
    with open(html_path, 'r', encoding='utf-8') as f:
        html = f.read()

    bundle_parts = []
    bundle_srcs = []

    def replace_script(match):
        src = match.group(1)
        if src.endswith(keep_head):
            return match.group(0)
        js_path = os.path.normpath(os.path.join(root, app, src))
        with open(js_path, 'r', encoding='utf-8') as jf:
            bundle_parts.append(f'/* {src} */\n' + jf.read() + '\n;')
        bundle_srcs.append(src)
        return ''

    new_html = script_re.sub(replace_script, html)
    if not bundle_parts:
        continue

    bundle_code = '\n'.join(bundle_parts).encode('utf-8')
    digest = hashlib.sha256(bundle_code).hexdigest()[:10]
    bundle_name = f'{app}.{digest}.js'
    bundle_out = os.path.join(assets_dir, bundle_name)
    with open(bundle_out, 'wb') as bf:
        bf.write(bundle_code)

    chk = subprocess.run(['node', '--check', bundle_out], capture_output=True, text=True)
    if chk.returncode != 0:
        raise RuntimeError(f'Syntax check failed for {bundle_name}: {chk.stderr}')

    tag = f'<script src="../assets/{bundle_name}"></script>\n'
    if '</body>' in new_html:
        new_html = new_html.replace('</body>', tag + '</body>', 1)
    elif '</html>' in new_html:
        new_html = new_html.replace('</html>', tag + '</html>', 1)
    else:
        raise RuntimeError(f'Missing closing body/html in {html_path}')
    with open(html_path, 'w', encoding='utf-8') as f:
        f.write(new_html)

    for src in bundle_srcs:
        if src.startswith('js/'):
            p = os.path.normpath(os.path.join(root, app, src))
            if os.path.exists(p):
                os.remove(p)

    print(f'Bundled {app}: {len(bundle_srcs)} scripts -> assets/{bundle_name} ({len(bundle_code)//1024} KB)')
PY

echo "Packaging vibeoffice.zip..."
rm -f vibeoffice.zip
(cd "$STAGE_DIR" && zip -qr "$OLDPWD/vibeoffice.zip" .)
ls -lh vibeoffice.zip
