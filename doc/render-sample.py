# Draws a Kelp file as the README's picture. Prints the window size to use:
#   python3 doc/render-sample.py examples/readme/Plans.kelp /tmp/sample.html
#   chrome --headless --force-device-scale-factor=2 --hide-scrollbars \
#     --window-size=W,H --screenshot=doc/kelp-example.png file:///tmp/sample.html
import re, html, sys
code = open(sys.argv[1]).read().rstrip("\n")
KW = {"import","go","js","as","export","opaque","type","effect","class","instance","match","if","else","abort","fn"}
tok = re.compile(r'(?P<com>//[^\n]*)|(?P<str>"[^"\n]*")|(?P<id>[A-Za-z_][A-Za-z0-9_]*)|(?P<op>->|\+\+|\.\.\.|==|[=|<>])|(?P<ws>\s+)|(?P<other>.)')
out = []
for m in tok.finditer(code):
    k, t = m.lastgroup, m.group(); e = html.escape(t)
    if k == "id":
        rest = code[m.end():]
        c = "kw" if t in KW else "ty" if t[0].isupper() else "fn" if rest.startswith(("(","[")) else "id"
        out.append(f'<span class="{c}">{e}</span>')
    elif k in ("com","str","op"): out.append(f'<span class="{k}">{e}</span>')
    else: out.append(e)
lines = code.count("\n") + 1; width = max(len(l) for l in code.split("\n"))
open(sys.argv[2],"w").write(f'''<!doctype html><meta charset="utf-8"><style>
html,body{{margin:0;background:#0d1117}}
pre{{margin:0;padding:36px 44px;font:16px/25px "JetBrains Mono","SF Mono",Menlo,monospace;color:#c9d1d9;white-space:pre}}
.kw{{color:#ff7b72}}.ty{{color:#79c0ff}}.fn{{color:#d2a8ff}}.str{{color:#a5d6ff}}.com{{color:#8b949e;font-style:italic}}.op{{color:#ff7b72}}
</style><pre>{"".join(out)}</pre>''')
print(int(width*9.7+88+8), lines*25+72)
