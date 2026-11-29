# scenario object parser: scn.load(path) -> list of Obj(cls, name, pos, record, props{name:(type, text)})
import collections
import re

Obj = collections.namedtuple('Obj', 'cls name pos record props')

HEAD = re.compile(r'(\S+) (.*) pos \(([-\d.e+ ]+)\) rot \(([-\d.e+ ]+)\) record (\d+)$')
PROP = re.compile(r'    (\S+)\s+t(\d+) x(\d+) (.*)$')


def load(path):
    objs = []
    cur = None
    for line in open(path, encoding='utf-8', errors='replace'):
        line = line.rstrip('\r\n')
        if not line.startswith(' '):
            m = HEAD.match(line)
            if not m:
                cur = None
                continue
            cur = Obj(m.group(1), m.group(2), tuple(float(x) for x in m.group(3).split()), int(m.group(5)),
                      collections.OrderedDict())
            objs.append(cur)
        elif cur is not None:
            m = PROP.match(line)
            if m:
                cur.props[m.group(1)] = (int(m.group(2)), m.group(4))
    return objs


def text(v):
    """the string value of a t4..t8 property ('...' or "..." repr) or the raw text"""
    v = v.strip()
    if len(v) >= 2 and v[0] in '\'"' and v[-1] == v[0]:
        try:
            return eval(v)
        except Exception:
            return v[1:-1]
    return v
