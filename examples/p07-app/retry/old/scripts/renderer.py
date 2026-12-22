"""Synthetic summary table."""
from pathlib import Path
import helper


def render():
    Path("out/table.csv").write_bytes(Path("out/frame.csv").read_bytes())
    helper.finish()
