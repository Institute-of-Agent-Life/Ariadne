# Synthetic P01 panel. Pass only estimation columns to R.
import csv
import sys


columns = ("product", "month", "ad", "post", "sales")
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(columns)
with open(sys.argv[1], encoding="utf-8", newline="") as source:
    for row in csv.DictReader(source):
        writer.writerow([row[name] for name in columns])
