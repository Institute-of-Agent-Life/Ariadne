"""Code-point alignment, rendering and local decisions, independent of scenarios."""
from fractions import Fraction
from pathlib import Path
import re
from xml.etree import ElementTree
from zipfile import ZipFile


def need(ok, why):
    if not ok:
        raise ValueError(why)


NUMBER = re.compile(r"[−+－﹣-]?[0-9０-９]+(?:[.．][0-9０-９]+)?[%％]?")
SPACE = re.compile(r"[\t-\r \x85\xa0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+")


def span(text, bounds):
    a,b = bounds
    need(type(a) is type(b) is int and 0<=a<=b<=len(text),"span code points")
    for m in NUMBER.finditer(text):
        need(not any(m.start()<x<m.end() for x in bounds),"span number boundary")
    return text[a:b]


def normalized(text):
    chars,offsets = [],[]
    for m in re.finditer(SPACE.pattern+"|.",text,re.S):
        ch=m[0]
        if SPACE.fullmatch(ch):
            if not chars:
                continue
            ch=" "
        elif "０"<=ch<="９" or "Ａ"<=ch<="Ｚ" or "ａ"<=ch<="ｚ":
            ch=chr(ord(ch)-0xfee0)
        chars.append(ch.lower() if "A"<=ch<="Z" else ch)
        offsets.append(m.span())
    if chars and chars[-1]==" ":
        chars.pop()
        offsets.pop()
    return "".join(chars),offsets


def norm(text):
    return normalized(text)[0]


def sim(a,b):
    x,y = norm(a),norm(b)
    if min(len(x),len(y))<5:
        return Fraction(x==y)
    def grams(s):
        return {s[i:i+5] for i in range(len(s)-4)}
    u,v = grams(x),grams(y)
    return Fraction(len(u&v),len(u|v))


def align(old,new,anchors=()):
    """Exact pairs (including moves), subdivisions, joins, then edits."""
    left,right = set(range(len(old))),set(range(len(new)))
    matches=[]
    def add(i,j,how,src=None,dst=None):
        a = src if src is not None else [0,len(old[i])]
        b = dst if dst is not None else [0,len(new[j])]
        x,y = span(old[i],a),span(new[j],b)
        def signs(t):
            return re.findall(NUMBER.pattern+r"|不|未|降低|提高|升|降|\bnot\b",t)
        matches.append(dict(old=i,new=j,source=a,target=b,how=how,
                            meaning_changed=signs(x)!=signs(y),
                            decision="inherited" if how=="same" else "needs_reconfirm"))
        left.discard(i)
        right.discard(j)
    for i in sorted(left):
        for j in sorted(right):
            if norm(old[i])==norm(new[j]):
                add(i,j,"same")
                break
    for reverse in (False,True):
        a,b,whole,pieces = (new,old,right,left) if reverse else (old,new,left,right)
        for i in sorted(whole):
            text,offsets = normalized(a[i])
            found=[]
            for j in sorted(pieces):
                part = norm(b[j])
                pos = text.find(part)
                while len(part)>=8 and pos>=0:
                    found.append((pos,j,pos+len(part)))
                    pos=text.find(part,pos+1)
            take,used,end=[],set(),0
            for p,j,q in sorted(found):
                if p>=end and j not in used:
                    take.append((p,j,q))
                    used.add(j)
                    end=q
            if len(take)>1 and sum(q-p for p,_,q in take)*5>=4*len(text):
                for p,j,q in take:
                    section=[offsets[p][0],offsets[q-1][1]]
                    if reverse:
                        add(j,i,"merged",dst=section)
                    else:
                        add(i,j,"split",src=section)
    for i,j in anchors:
        if i in left and j in right:
            add(i,j,"edited")
    for score,_,i,j in sorted((-sim(old[i],new[j]),i+j,i,j) for i in left for j in right):
        if i in left and j in right and -score>=Fraction(3,5):
            add(i,j,"edited")
    # A positional fallback requires two unambiguous, still paired neighbours.
    paired={m["old"]:m["new"] for m in matches if m["how"] in ("same","edited")}
    for i in sorted(left):
        a=max((k for k in paired if k<i),default=None)
        b=min((k for k in paired if k>i),default=None)
        if a is not None and b is not None:
            options=[j for j in sorted(right) if paired[a]<j<paired[b]]
            if options:
                add(i,options[0],"rewritten")
    return sorted(matches,key=lambda x:(x["old"],x["new"]))


def rebase(old,new,anchors=()):
    pairs=align(old,new,anchors)
    result=[]
    for j in range(len(new)):
        origins=[m for m in pairs if m["new"]==j]
        same=len(origins)==1 and origins[0]["how"]=="same"
        result.append(dict(id="old-"+str(origins[0]["old"]) if same else "new-"+str(j),
            anchors="inherited" if same else "pending",
            decision="inherited" if same else "needs_reconfirm",
            sources=[[m["old"],m["source"]] for m in origins]))
    return result


def intersects(a,b):
    x,y=a[:2]
    p,q=b[:2]
    return max(x,p)<min(y,q) or x==y==p==q or x<p==q<y or p<x==y<q


def conflicts(edits):
    return any(a!=b and intersects(a,b) for i,a in enumerate(edits) for b in edits[:i])


def render(text,edits,cuts,order,merge):
    need(not conflicts(edits),"text_conflict")
    bounds=[0]+list(cuts)+[len(text)]
    need(sorted(set(bounds))==bounds and sorted(order)==list(range(len(bounds)-1)),"structure_conflict")
    pieces=[]
    for a,b in zip(bounds,bounds[1:]):
        part=span(text,(a,b))
        for x,y,s in sorted(set(map(tuple,edits)),reverse=True):
            span(text,(x,y))
            need(not x<b<y,"cut_conflict")
            if a<=x and y<=b and (x<b or b==len(text)):
                part=part[:x-a]+s+part[y-a:]
        pieces.append(part)
    result=[pieces[k] for k in order]
    return ["".join(result)] if merge else result


def decide(text,keys,events):
    active={}
    identities={}
    history=[]
    from records import sequence,sha
    for e in sequence(events,"paper.json.decisions"):
        need(e["op"]=="decide" and e["prev"]==e["seq"]-1,"paper.json.decisions prev/op")
        need(e["old_sha256"]==sha(text.encode()),"paper.json.decisions old text")
        item=e["item"]
        withdrawn=False
        for part in e["spans"]:
            action,bounds,value,settles=(part[k] for k in ("action","span","text","settles"))
            need(type(value) is str and bool(value)==(action in ("accept","edit")),
                 "paper.json.decisions."+str(e["seq"]-1)+".spans.text action")
            need(action!="withdraw" or not settles,"paper.json.decisions withdraw cannot add settles")
            withdrawn|=action=="withdraw"
            span(text,bounds)
            need(set(settles)<=set(keys),"settles key")
            for prior in list(active):
                name,x,y=prior
                if name!=item:
                    continue
                if bounds[0]<=x<=y<=bounds[1]:
                    del active[prior]
                    del identities[prior]
                elif intersects(bounds,(x,y)):
                    raise ValueError("range_conflict")
            if action!="withdraw":
                active[(item,*bounds)]=(action,value,settles)
                identities[(item,*bounds)]=dict(item=item,item_version=e["item_version"],
                    candidate_sha256=e["candidate_sha256"],span=bounds,text=value,action=action)
        edits=[(x,y,v) for (_,x,y),(act,v,_) in active.items() if act in ("accept","edit")]
        closed={k for act,_,ks in active.values() if act!="discuss" for k in ks}
        history.append(dict(active=list(identities.values()),text=render(text,edits,[],[0],False)[0],open=sorted(set(keys)-closed),
                            recheck=withdrawn and bool(edits)))
    return history


class Document(list):
    """Visible paragraphs plus note. Anchor is a code point offset in the body."""


def read_docs(root):
    from hashlib import sha256
    raw=(root/"paper.md").read_bytes()
    body,note=raw.decode().strip().rsplit("\n\n",1)
    need(body.count("[^1]")==1 and note.startswith("[^1]: "),"paper.md footnote")
    md=Document(body.replace("[^1]","").split("\n\n")+[note[6:]])
    md.anchor=body.index("[^1]")
    md.digest=sha256(raw).hexdigest()
    tex=(root/"paper.tex").read_text().strip()
    marks=list(re.finditer(r"\\footnote\{([^{}]+)\}",tex))
    need(len(marks)==1 and marks[0].start()==md.anchor and marks[0][1]==md[-1],"paper.tex footnote")
    need(tex[:md.anchor]+tex[marks[0].end():]=="\n\n".join(md[:-1]),"paper.tex paragraphs")
    with ZipFile(root/"paper.docx") as z:
        need(len(set(z.namelist()))==len(z.infolist())<=12 and
             sum(i.file_size for i in z.infolist())<1000000,"paper.docx limits")
        doc,foot = (ElementTree.fromstring(z.read("word/"+p+".xml")) for p in ("document","footnotes"))
    ns="{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"
    paras=list(doc.iter(ns+"p"))+list(foot.iter(ns+"p"))
    parsed=["".join(x.text or "" for x in p.iter(ns+"t")) for p in paras]
    offset=0
    anchors=[]
    for paragraph in doc.iter(ns+"p"):
        for node in paragraph.iter():
            if node.tag==ns+"t":
                offset+=len(node.text or "")
            if node.tag==ns+"footnoteReference":
                anchors.append((offset,node.get(ns+"id")))
        offset+=2
    need(parsed==md and foot.find(ns+"footnote") is not None and
         anchors==[(md.anchor,foot.find(ns+"footnote").get(ns+"id"))],"paper.docx paragraphs/footnote")
    def sentences(p):
        return re.findall(r".+?(?:[。！？!?]|(?<!\d)\.|\.(?!\d)|$)[”’）]*",p)
    first=list(paras[0].iter(ns+"t"))
    need(len(first)>1 and len(first[0].text)<len(sentences(parsed[0])[0]),"paper.docx cross-node")
    need([sentences(p) for p in md]==[sentences(p) for p in parsed],"paper.docx sentences")
    offset=len(md[0])+2
    index=0
    md.note=None
    for paragraph in md[1:-1]:
        for sentence in sentences(paragraph):
            if offset<md.anchor<=offset+len(sentence):
                md.note=dict(sentence_id=index,span=[0,len(sentence)],note_text=md[-1])
            index+=1
            offset+=len(sentence)
        offset+=2
    need(md.note is not None,"paper.md footnote sentence")
    return md

def bookmark(sentence,modes,current):
    need(sentence in current,'graph.json.reading sentence missing')
    saved=None
    prior=None
    for mode in modes:
        if mode!="dual" and prior=="dual":
            saved=sentence
        if mode=="dual" and saved in current:
            sentence=saved
        prior=mode
    return sentence if prior=="dual" and saved else None


def transitions(events,revisit):
    rejected=False
    flags=[]
    for event in events:
        if event=="rejected":
            rejected=True
        flags.append(rejected and event in revisit)
    return flags
