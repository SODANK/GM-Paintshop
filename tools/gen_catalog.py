"""Generate main/paintshop_catalog.go: every livery each ship hull can wear.

usage: python tools/gen_catalog.py [--client "E:\\EVEmu - 3913a"] [--sql C:\\GuriMoon\\sql] [--report]

Python 3, run by hand when the client or the type tables change. Not part of the build.

A hull is the folder a stock ship model lives in, named by its code: model/ship/amarr/af4/af4.blue
is hull "af4". A livery is any other ship model file whose name starts with that code
(af4_sarum.blue, af4_t2a.blue) and that loads the hull's own mesh: it references one of the .tri
files the stock model loads from the hull folder. That rules out boosters, trails, effect
attachments and different ships that only share a prefix.

Each livery gets a label:
  - "<Type> pattern" when a type with a market group uses that model (a live ship's skin: an
    Executioner can wear the Crusader's look);
  - otherwise the faction folder it sits in ("Model/Ship/Tash-Murkon/" -> "Tash-Murkon"), or in a
    race folder the file suffix ("ac1_imperialnavy" -> "Imperial Navy"). Those are the models CCP
    shipped and never gave a type for sale (some are NPC hulls).

A type's hull is the code of its own model, so a Crusader (af4_t2a.blue) sees every af4 livery,
the Executioner's stock look among them. The server leaves out the model the type already wears.
"""
import argparse
import collections
import os
import re
import struct
import sys

PATH_RE = re.compile(rb"res:[/\\][A-Za-z0-9_\-./\\ ]+?\.tri", re.I)
SKIP_WORDS = ('booster', 'afx', 'ai1', 'trail', '/color/', 'wreck', 'lod', 'shadow')

# Folders under model/ship/ that hold a race's stock hulls. A livery in one of these is labelled by
# its file suffix; a livery anywhere else is labelled by its folder (the faction it was made for).
RACE_FOLDERS = {'amarr', 'caldari', 'gallente', 'minmatar', 'jove', 'ore', 'concord', 'pirate',
                'angel', 'serpentis', 'sansha', 'soct', 'special'}

# Folder or suffix names that camel-case splitting gets wrong, by lower-case name.
LABELS = {
    'amarr_markii': 'Amarr Navy Mk II', 'caldari_markii': 'Caldari Navy Mk II',
    'gallente_markii': 'Gallente Navy Mk II', 'minmatar_markii': 'Minmatar Navy Mk II',
    'mnavy': 'Minmatar Navy', 'cnavy': 'Caldari Navy', 'gnavy': 'Gallente Navy',
    'caldarinavy': 'Caldari Navy', 'amarrnavy': 'Amarr Navy', 'gallentenavy': 'Gallente Navy',
    'imperialnavy': 'Imperial Navy', 'bloodraider': 'Blood Raider', 'laidai': 'Lai Dai',
    'intakisyndicate': 'Intaki Syndicate', 'mordus': "Mordu's Legion", 'eom': 'EoM',
    'imperialaramaments': 'Imperial Armaments', 'emperorguard': "Emperor's Guard",
    'v2': 'Variant 2', 'v3': 'Variant 3',
}


def norm(p):
    return p.replace('\\', '/').lower()


def load_ship_models(client):
    """Return {lower path: (original path, bytes)} for every ship .blue in the .stuff archives."""
    out = {}
    for fn in sorted(os.listdir(client)):
        if not fn.endswith('.stuff'):
            continue
        with open(os.path.join(client, fn), 'rb') as f:
            c = f.read()
        n = struct.unpack_from('<I', c, 0)[0]
        pos = 4
        ents = []
        for _ in range(n):
            sz, ln = struct.unpack_from('<II', c, pos)
            pos += 8
            p = c[pos:pos + ln].decode('latin1')
            pos += ln + 1
            ents.append((p, sz))
        off = pos
        for p, sz in ents:
            k = norm(p)
            if k.startswith('res/model/ship/') and k.endswith('.blue'):
                out[k[4:]] = (p.replace('\\', '/')[4:], c[off:off + sz])
            off += sz
    return out


def sql_dicts(path):
    """Minimal mysqldump INSERT parser."""
    text = open(path, encoding='utf-8', errors='replace').read()
    m = re.search(r"CREATE TABLE `[^`]+` \((.*?)\n\)", text, re.S)
    cols = [l.strip().split('`')[1] for l in m.group(1).splitlines() if l.strip().startswith('`')]
    out = []
    for m in re.finditer(r"INSERT INTO `[^`]+` (?:\([^)]*\) )?VALUES ", text):
        i = m.end()
        n = len(text)
        while i < n:
            while i < n and text[i] in ' ,\n\r\t':
                i += 1
            if i >= n or text[i] == ';':
                break
            i += 1
            row = []
            while True:
                while text[i] == ' ':
                    i += 1
                if text[i] == "'":
                    i += 1
                    buf = []
                    while True:
                        ch = text[i]
                        if ch == '\\':
                            buf.append({'n': '\n', 'r': '\r', 't': '\t', '0': '\0'}.get(text[i + 1], text[i + 1]))
                            i += 2
                        elif ch == "'":
                            if text[i + 1] == "'":
                                buf.append("'")
                                i += 2
                            else:
                                i += 1
                                break
                        else:
                            buf.append(ch)
                            i += 1
                    row.append(''.join(buf))
                else:
                    j = i
                    while text[j] not in ',)':
                        j += 1
                    tok = text[i:j].strip()
                    if tok == 'NULL':
                        row.append(None)
                    else:
                        try:
                            row.append(int(tok))
                        except ValueError:
                            try:
                                row.append(float(tok))
                            except ValueError:
                                row.append(tok)
                    i = j
                if text[i] == ',':
                    i += 1
                    continue
                i += 1
                break
            out.append(dict(zip(cols, row)))
    return out


def tris(blob):
    return set(norm(m.group().decode('latin1')).replace('res:/', '') for m in PATH_RE.finditer(blob))


def code_of(path):
    """model/ship/amarr/af4/af4_t2a.blue -> af4"""
    return os.path.basename(path)[:-5].split('_')[0].lower()


def pretty(name):
    """'Tash-Murkon' -> 'Tash-Murkon', 'IntakiSyndicate' -> 'Intaki Syndicate', 'guristas' -> 'Guristas'."""
    if name.lower() in LABELS:
        return LABELS[name.lower()]
    words = re.sub(r'([a-z])([A-Z])', r' ', name).replace('_', ' ').split()
    return ' '.join(w[:1].upper() + w[1:] for w in words) or name


def cut_label(path, code):
    """Label a livery no live type wears: its faction folder, or in a race folder its suffix."""
    parts = path.split('/')  # model/ship/<folder>/...
    folder = parts[2]
    if folder.lower() not in RACE_FOLDERS:
        return pretty(folder)
    name = os.path.basename(path)[:-5]
    return pretty(name.split('_', 1)[1] if '_' in name else name)


def go_str(s):
    return '"' + s.replace('\\', '\\\\').replace('"', '\\"') + '"'


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--client', default=r'E:\EVEmu - 3913a')
    ap.add_argument('--sql', default=r'C:\GuriMoon\sql')
    ap.add_argument('--out', default=os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'main', 'paintshop_catalog.go'))
    ap.add_argument('--report', action='store_true', help='print the table instead of writing Go')
    a = ap.parse_args()

    models = load_ship_models(a.client)
    graphics = {g['graphicID']: g for g in sql_dicts(os.path.join(a.sql, 'evegraphics.sql'))}
    types = sql_dicts(os.path.join(a.sql, 'invtypes.sql'))
    ship_groups = set(g['groupID'] for g in sql_dicts(os.path.join(a.sql, 'invgroups.sql')) if g['categoryID'] == 6)

    # Live ship skins: model path -> ship type names (category 6, with a market group) that wear it.
    live = collections.defaultdict(list)
    for t in sorted(types, key=lambda t: t['typeID']):
        u = ((graphics.get(t['graphicID']) or {}).get('url3D') or '')
        k = norm(u).replace('res:/', '')
        if t.get('marketGroupID') and t['groupID'] in ship_groups and k in models:
            live[k].append(t['typeName'])

    # Stock hulls: model/ship/<race>/<code>/<code>.blue
    hulls = {}
    for k in models:
        p = k.split('/')
        if len(p) == 5 and p[4] == p[3] + '.blue':
            hulls[p[3]] = k
    hull_tris = {}
    for code, k in hulls.items():
        folder = k.rsplit('/', 1)[0] + '/'
        own = set(t for t in tris(models[k][1]) if t.startswith(folder))
        if own:
            hull_tris[code] = own

    catalog = collections.defaultdict(list)
    for k, (orig, blob) in sorted(models.items()):
        if any(w in k for w in SKIP_WORDS):
            continue
        code = code_of(k)
        own = hull_tris.get(code)
        if not own or not (tris(blob) & own):
            continue
        if live.get(k):
            label = live[k][0] + ' pattern'
        else:
            if os.path.basename(k)[:-5] == code:
                continue  # an unused stock hull: nothing to show for it
            label = cut_label(orig, code)
        catalog[code].append((k, label, 'res:/' + orig))

    # Unique labels inside a hull, sorted. CCP shipped some liveries twice (a race folder and a
    # faction folder): a byte-identical copy is dropped, a real variant is numbered.
    roman = ['', ' II', ' III', ' IV', ' V', ' VI']
    for code, items in catalog.items():
        by_label = collections.OrderedDict()
        for k, l, u in sorted(items):
            by_label.setdefault(l, []).append((k, l, u))
        fixed = []
        for l, group in by_label.items():
            seen_blobs = set()
            n = 0
            for k, _, u in group:
                blob = models[k][1]
                if blob in seen_blobs:
                    continue
                seen_blobs.add(blob)
                fixed.append((k, l + roman[min(n, len(roman) - 1)], u))
                n += 1
        catalog[code] = sorted(fixed, key=lambda x: x[1].lower())

    n_live = sum(1 for items in catalog.values() for k, _, _ in items if live.get(k))
    n_all = sum(len(v) for v in catalog.values())
    if a.report:
        for code in sorted(catalog):
            for k, l, u in catalog[code]:
                print(code, '\t', l, '\t', u)
        print('hulls', len(catalog), 'liveries', n_all, 'live', n_live, 'cut', n_all - n_live, file=sys.stderr)
        return

    lines = [
        '// Code generated by tools/gen_catalog.py. DO NOT EDIT.',
        '',
        'package main',
        '',
        '// paintshopCatalog maps a hull code (the stock model file name, "af4") to the liveries that',
        '// hull can wear. %d hulls, %d liveries (%d worn by ships for sale, %d by no ship for sale).' % (len(catalog), n_all, n_live, n_all - n_live),
        'var paintshopCatalog = map[string][]paintshopLivery{',
    ]
    for code in sorted(catalog):
        lines.append('\t%s: {' % go_str(code))
        for k, l, u in catalog[code]:
            lines.append('\t\t{Key: %s, Label: %s, URL: %s},' % (go_str(k), go_str(l), go_str(u)))
        lines.append('\t},')
    lines.append('}')
    with open(a.out, 'w', encoding='ascii', newline='\n') as f:
        f.write('\n'.join(lines) + '\n')
    print('wrote', os.path.abspath(a.out), '- hulls', len(catalog), 'liveries', n_all, 'live', n_live, 'cut', n_all - n_live)


if __name__ == '__main__':
    main()
