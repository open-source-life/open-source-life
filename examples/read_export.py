"""External research example: python read_export.py export.zip [output.parquet].
Install duckdb in your research environment; it is not an application dependency.
"""
import hashlib
import csv
import json
import pathlib
import sys
import tempfile
import zipfile
import duckdb

with zipfile.ZipFile(sys.argv[1]) as archive, tempfile.TemporaryDirectory() as work:
    manifest = json.loads(archive.read('manifest.json'))
    for name, checksum in manifest['files'].items():
        assert hashlib.sha256(archive.read(name)).hexdigest() == checksum, name
    data = pathlib.Path(work) / 'items.csv'
    data.write_bytes(archive.read('items.csv'))
    with data.open(newline='', encoding='utf-8') as source:
        column_names = next(csv.reader(source))
    assert set(column_names) == set(manifest['csv_types'])
    relation = duckdb.read_csv(str(data), header=True, auto_detect=False,
                              columns={name: manifest['csv_types'][name] for name in column_names},
                              na_values=manifest['csv_missing_value'],
                              force_not_null=[name for name in column_names if name != 'updated_at'])
    assert relation.count('*').fetchone()[0] == manifest['row_counts']['items']
    print(relation.limit(5))
    print('Units:', manifest['units'])
    print('Coverage:', manifest['coverage'])
    if len(sys.argv) == 3:
        relation.write_parquet(sys.argv[2])
