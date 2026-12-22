"""Reconstruct only the synthetic input CSVs. No reference results are read."""
import csv
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parent
# Month numbers. Only enforcement bulletins count as dated events.
EVENTS = {1:[1,5], 2:[3], 3:[6], 4:[4], 5:[8], 7:[1,3,6,8], 8:[2,4,7],
          9:[1,5,7], 10:[2], 11:[7]}


def save(path, rows):
    path.parent.mkdir(parents=True,exist_ok=True)
    with path.open("w", newline="",encoding="utf8") as f:
        w = csv.DictWriter(f,rows[0],lineterminator="\n")
        w.writeheader()
        w.writerows(rows)


def make(root, last):
    data = root/"data"
    apps, panel, notices, events, active = [], [], [], [], []
    for i in range(1,13):
        app = f"a{i:02}"
        dev = (i-1)//3+1
        score = (i if dev==2 else 20+i)
        if i in (1,7,8,9):
            score = 90
        if last==9:
            score = {1:60,3:100,12:90}.get(i,score)
        apps.append(dict(app=app,developer=f"dev{dev}",in_original=int(last==8 or i!=9),score=score))
        for m in range(1,last+1):
            month = f"2025-{m:02}"
            active.append(dict(app=app,month=month,active=10+(13*i*m+7*m*m+i*i)%31))
            if (i,m)==(12,8):
                continue
            unit = app+"-"+month
            event = m in EVENTS.get(i,[]) or (last==9 and m==9 and i in (3,7))
            count = (6 if dev==3 else 1) if event else 0
            x = count/8
            y = (i+m)/10 + (-4 if dev==3 else .25)*x + ((17*i*m+i*m*m)%23-11)/100
            panel.append(dict(unit=unit,app=app,month=month,y=y,dev3=int(dev==3),x_dev3=x*(dev==3)))
            for j in range(8+int(event and i%2)):
                k = j%8
                label = int(k<count)
                key = f"n{i:02}{m:02}{j:02}"
                day = 31 if (i,m)==(1,1) else 6+k
                date = f"{month}-{day:02}"
                text = f"合成 {unit} 第{k+1}項" + ("違規通報" if label else "未發現違規")
                notices.append(dict(notice_id=key,unit=unit,text=text,account=f"s{j}",seq=len(notices)+1,
                                    source="合成轉載" if j==8 else "合成月報",label=label))
                if label:
                    events.append(dict(notice_id=key,app=app,notice_date=date))
    # Fit the other eleven products, then put a06 directly on the fitted
    # month effects. Its response residuals vanish even with a missing cell.
    if last==8:
        save(data/"panel.csv",panel)
        code = """
        d <- read.csv('panel.csv')
        d$x <- .125 * (d$unit %in% commandArgs(TRUE)) + d$x_dev3
        f <- lm(y ~ x + factor(app) + factor(month), d, subset=app!='a06')
        cat(sprintf('%.16g', c(0,coef(f)[grep('month', names(coef(f)))])))
        """
        keys = sorted({n["unit"] for n in notices if n["label"] and n["unit"][:3] not in ("a07","a08","a09")})
        values = subprocess.check_output(["Rscript","--vanilla","-e",code,*keys],cwd=data,text=True)
        for r,value in zip((r for r in panel if r["app"]=="a06"),values.split()):
            r["y"] = .7+float(value)
    else:
        with (ROOT/"data/panel.csv").open() as f:
            old = {r["unit"]:r["y"] for r in csv.DictReader(f)}
        for r in panel:
            r["y"] = old.get(r["unit"],r["y"])
    save(data/"history.csv",[dict(app=r["app"],month=r["month"],
                                   x=(.75 if r["dev3"] else .125) if int(r["month"][-2:]) in EVENTS.get(int(r["app"][1:]),[]) or (r["month"]=="2025-09" and r["app"] in ("a03","a07")) else 0)
                             for r in panel])
    for name,rows in [("products",apps),("panel",panel),("bulletins",notices),("notices",events),("activity",active)]:
        save(data/(name+".csv"),rows)
    for month in sorted({r["month"] for r in active}):
        save(data/"exports"/(month+".csv"),[r for r in active if r["month"]==month])


if __name__=="__main__":
    make(ROOT,8)
    make(ROOT/"batch2",9)
