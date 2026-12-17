"""Bounded text extraction from an upload on stdin. Never unpack files to disk."""
import io
import os
import re
import resource
import subprocess
import sys
import tempfile
import zipfile
import xml.etree.ElementTree as ET

resource.setrlimit(resource.RLIMIT_AS, (256 << 20, 256 << 20))
resource.setrlimit(resource.RLIMIT_CPU, (9, 10))
if os.getuid() == 0:
    os.setgroups([])
    os.setgid(65534)
    os.setuid(65534)
ext = sys.argv[1]
data = sys.stdin.buffer.read(10 << 20)
tools = {'.pdf': ['pdftotext', '-layout', '-', '-'], '.doc': ['antiword', '-'],
         '.xls': ['xls2csv'], '.ppt': ['catppt']}
limit = 1 << 20


def extract():
    if ext in tools:
        with tempfile.NamedTemporaryFile(suffix=ext) as source:
            source.write(data)
            source.flush()
            args = tools[ext]
            if ext in ('.xls', '.ppt'):
                args = args + [source.name]
            result = subprocess.run(args, input=data, stdout=subprocess.PIPE,
                                    stderr=subprocess.DEVNULL, timeout=11, check=True)
        yield result.stdout.decode('utf8', 'replace')
        return
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        if sum(f.file_size for f in z.infolist()) > 32 << 20:
            raise ValueError('large archive')
        paths = {'.docx': r'word/document.xml', '.xlsx': r'xl/worksheets/sheet\d+\.xml',
                 '.pptx': r'ppt/slides/slide\d+\.xml'}
        names = sorted((n for n in z.namelist() if re.fullmatch(paths[ext], n)), key=lambda n: (len(n), n))
        if not names:
            raise ValueError('missing document')
        strings = []
        if ext == '.xlsx' and 'xl/sharedStrings.xml' in z.namelist():
            strings = [''.join(s.itertext()) for s in ET.fromstring(z.read('xl/sharedStrings.xml'))]
        for name in names:
            root = ET.fromstring(z.read(name))
            if ext != '.xlsx':
                for p in root.findall('.//{*}p'):
                    yield ''.join(t.text or '' for t in p.findall('.//{*}t'))
                continue
            yield name
            for row in root.findall('.//{*}row'):
                cells = []
                for cell in row.findall('{*}c'):
                    val = cell.findtext('{*}v', default='')
                    if cell.get('t') == 's':
                        val = strings[int(val)]
                    if cell.get('t') == 'inlineStr':
                        val = ''.join(cell.itertext())
                    cells.append(val)
                yield '\t'.join(cells)


for line in extract():
    raw = (line.replace('\x00', '') + '\n').encode()
    limit -= len(raw)
    if limit < 0:
        raise ValueError('too much text')
    sys.stdout.buffer.write(raw)
