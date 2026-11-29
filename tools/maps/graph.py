# Parses a F.E.A.R. 3 material graph dump into nodes (index -> type, props) and edges; prints the
# Diffuse Albedo expression.
import io, re, sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, rorf, convert_level as cl


def parse(text):
    nodes, edges = [], []
    sec = None
    cur = None
    for line in text.splitlines():
        if line.startswith('Nodes:'):
            sec = 'n'; continue
        if line.startswith('Edges:'):
            sec = 'e'; continue
        if line and not line.startswith(' '):
            sec = None; continue
        if sec == 'n':
            m = re.match(r'^    (\w+):\s*$', line)
            if m:
                cur = {'type': m.group(1)}; nodes.append(cur); continue
            m = re.match(r'^        (\w+) = (.*)$', line)
            if m and cur is not None:
                cur[m.group(1)] = m.group(2)
            m = re.match(r"^            file = '(.*)'", line)
            if m and cur is not None:
                cur['file'] = m.group(1)
            m = re.match(r'^                Value = (\[.*\])', line)
            if m and cur is not None and cur['type'] == 'ComponentRandomColor':
                cur.setdefault('palette', []).append(eval(m.group(1)))
        elif sec == 'e':
            if re.match(r'^    edge:', line):
                cur = {}; edges.append(cur); continue
            m = re.match(r"^        (\w+) = '?([^']*)'?$", line)
            if m:
                cur[m.group(1)] = int(m.group(2)) if m.group(1).endswith('node') else m.group(2)
    return nodes, edges


def expr(nodes, edges, node, out, depth=0):
    n = nodes[node]
    ins = {e['input_name']: (e['output_node'], e['output_name']) for e in edges if e['input_node'] == node}
    t = n['type'].replace('Component', '')
    if t == 'Texture':
        return 'tex(%s).%s' % (n.get('file', '?').rsplit(chr(92), 1)[-1], out)
    if t == 'NamedColor':
        return 'color%s.%s' % (n.get('value'), out)
    if t == 'RandomColor':
        return 'random%s' % n.get('palette')
    if depth > 8:
        return '...'
    args = ', '.join('%s=%s' % (k, expr(nodes, edges, v[0], v[1], depth + 1)) for k, v in sorted(ins.items()) if k != 'UVs')
    return '%s.%s(%s)' % (t, out, args)


if __name__ == '__main__':
    store = assets.Assets(cl.F3, sys.argv[1])
    for mp in sys.argv[2:]:
        r = rorf.Rorf(store.read(mp)); buf = io.StringIO(); r.dump(out=buf)
        nodes, edges = parse(buf.getvalue())
        e = next((e for e in edges if e['input_node'] == 0 and e['input_name'] == 'Diffuse Albedo'), None)
        print(mp, '->', expr(nodes, edges, e['output_node'], e['output_name']) if e else None)
