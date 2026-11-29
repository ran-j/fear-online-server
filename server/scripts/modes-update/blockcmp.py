import re
def blocks(p):
    out=[];cur=None
    for l in open(p,encoding='utf-8',errors='replace'):
        if l.startswith('#### '):
            cur=[l.strip(),[]]; out.append(cur); continue
        if cur is not None and l.strip():
            x=re.sub(r'^[0-9a-f]{6} ','',l.rstrip())
            x=re.sub(r'(Jump|If) -> \w+',r'\1',x); x=re.sub(r'-> ?[0-9a-fx]+','->',x)
            cur[1].append(x)
    return out
for m in ('mp','main'):
    a=blocks(m+'_live.txt'); b=blocks(m+'_new.txt')
    diff=[i for i,(x,y) in enumerate(zip(a,b)) if x[1]!=y[1]]
    print(m,'blocks',len(a),len(b),'differing:',len(diff))
    for i in diff:
        text=' '.join(b[i][1])
        print('   block',i,'lines',len(a[i][1]),'->',len(b[i][1]),'| King of the Hill:', 'King of the Hill' in text, '| ClickModeTabByModeInfo:', 'ClickModeTabByModeInfo' in text, '| m_bOneMode:', text.count('m_bOneMode'), '| nONEMODE:', text.count('nONEMODE'))
