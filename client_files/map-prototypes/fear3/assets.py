# F.E.A.R. 3 asset access: finds a file by its game path (as level and object
# files name them: any case, "/" or "\", with or without a leading slash) in
# the game's packs and extracts it to a cache folder the first time.
# Packs are searched in override order: Patch, the DLCs, then Resource,
# Preloads and Boot.
import os
import pickle

import dspack

PACKS = ['Patch', 'DLC_MP2', 'DLC_MP1', 'Resource', 'Preloads', 'Boot']


def norm(path):
    p = path.replace('\\', '/')
    while '//' in p:  # some files store paths with doubled backslashes
        p = p.replace('//', '/')
    return p.strip('/').lower()


class Assets:
    def __init__(self, game, cache):
        self.cache = cache
        self.packs = {}
        self.index = {}
        os.makedirs(cache, exist_ok=True)
        index_file = os.path.join(cache, 'index.pickle')
        if os.path.exists(index_file):
            self.index = pickle.load(open(index_file, 'rb'))
        else:
            for name in reversed(PACKS):  # later wins: search order first
                p = os.path.join(game, 'resources', name + '.dsPack')
                if not os.path.exists(p):
                    continue
                for path, size, packed, offset in dspack.Pack(p).entries():
                    self.index[norm(path)] = (name, size, packed, offset)
            pickle.dump(self.index, open(index_file, 'wb'))
        self.game = game

    def pack(self, name):
        if name not in self.packs:
            self.packs[name] = dspack.Pack(os.path.join(self.game, 'resources', name + '.dsPack'))
        return self.packs[name]

    def exists(self, path):
        return norm(path) in self.index

    def path(self, path):
        """Local file for a game path, extracted on first use; None if no pack has it."""
        key = norm(path)
        if key not in self.index:
            return None
        local = os.path.join(self.cache, *key.replace('$', '_').split('/'))
        if not os.path.exists(local):
            name, size, packed, offset = self.index[key]
            data = self.pack(name).read(size, packed, offset)
            os.makedirs(os.path.dirname(local), exist_ok=True)
            tmp = local + '.part'
            open(tmp, 'wb').write(data)
            os.replace(tmp, local)
        return local

    def read(self, path):
        local = self.path(path)
        return open(local, 'rb').read() if local else None
