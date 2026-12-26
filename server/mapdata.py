"""Rebuilds places.tsv.gz and web/world.json from GeoNames and Natural Earth.

Usage: python3 mapdata.py <folder with the downloads listed in README.md>
"""
import csv
import gzip
import json
import re
import sys
from pathlib import Path

source = Path(sys.argv[1])
project = Path(__file__).parent
csv.field_size_limit(10**7)


def table(name):
    with open(source / name, encoding="utf-8") as file:
        lines = (line for line in file if not line.startswith("#"))
        return list(csv.reader(lines, delimiter="\t", quoting=csv.QUOTE_NONE))


def is_town(row):
    is_section_or_ruin = row[7] in ("PPLX", "PPLH", "PPLQ", "PPLW")
    is_numbered_district = re.match(r"\w+ \d\d ", row[2])
    return not is_section_or_ruin and not is_numbered_district


def build_places():
    countries = {row[0]: row[4] for row in table("countryInfo.txt")}
    regions = {row[0]: row[2] for row in table("admin1CodesASCII.txt")}
    towns = [row for row in table("cities5000.txt") if is_town(row)]
    towns.sort(key=lambda town: -int(town[14]))
    rows = [
        "\t".join([town[4], town[5], town[2], regions.get(f"{town[8]}.{town[10]}", ""), countries[town[8]]])
        for town in towns
    ]
    packed = gzip.compress("\n".join(rows).encode(), mtime=0)
    (project / "places.tsv.gz").write_bytes(packed)


def rings(geometry):
    shape, points = geometry["type"], geometry["coordinates"]
    if shape == "LineString":
        return [points]
    if shape == "MultiPolygon":
        return [ring for polygon in points for ring in polygon]
    return points


def lines(name):
    features = json.loads((source / name).read_text())["features"]
    return [
        [round(value, 2) for point in ring for value in point[:2]]
        for feature in features
        for ring in rings(feature["geometry"])
    ]


def build_world():
    world = {
        "land": lines("ne_50m_land.geojson"),
        "lakes": lines("ne_50m_lakes.geojson"),
        "borders": lines("ne_50m_admin_0_boundary_lines_land.geojson"),
        "regions": lines("ne_50m_admin_1_states_provinces_lines.geojson"),
    }
    (project / "web/world.json").write_text(json.dumps(world, separators=(",", ":")))


build_places()
build_world()
