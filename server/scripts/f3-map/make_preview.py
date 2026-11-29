# Map picture for the map picker / loading screen (patch_minimap_f3.py): a
# 512x1024 DXT1 .tex whose centred 512x256 band (the part the menu shows) is a
# 2:1 crop of a F.E.A.R. 3 loading screen (the right part, without the
# thumbnails), over a darkened stretch of the same scene.
# usage: make_preview.py <loading screen png (1280x720)> <out .tex>
import os
import sys

import numpy as np
from PIL import Image, ImageEnhance

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', '..', 'client_files', 'map-prototypes',
                                'fear3'))
import texconv  # noqa: E402

src, out = sys.argv[1:3]
im = Image.open(src).convert('RGB')
assert im.size == (1280, 720), im.size
bg = im.crop((700, 0, 1060, 720)).resize((512, 1024), Image.LANCZOS)
bg = Image.eval(bg, lambda v: int(v * 0.45))
band = ImageEnhance.Brightness(im.crop((390, 150, 1280, 595)).resize((512, 256), Image.LANCZOS)).enhance(1.45)
bg.paste(band, (0, 384))
data = texconv.tex_dxt1(np.asarray(bg), 8)
open(out, 'wb').write(data)
print(out, len(data))
