# Weapon names for the HUD. The bottom-right weapon name is the string
# "I_N_<weapon record, spaces removed>" of Game\database_string\...\Loki.strdb
# (N_Assault Rifle -> I_N_N_AssaultRifle -> "Patten PK470"). 56 weapon records
# of Arsenal/Weapons/{Multiplayer,AI} have no such string - the AI soldiers'
# weapons above all - so a Soul King player who takes over a soldier saw
# "[ERROR: Invalid String ID]" (the sniper's "Sniper Rifle"). Adds every missing
# key with a readable name, to each language's table (English text: the game
# ships English names in every table for weapons). Keys already there are left.
#
# usage: strdb_weapon_names.py <in Loki.strdb> <out Loki.strdb>
import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'f3-map'))
import strdb_labels as sl  # noqa: E402  (SKDB v5 pack/unpack)

NAMES = {
    '1_AR_AK': 'AK-47', '1_AR_Aug_A3': 'AUG A3', '1_AR_M4_AIBot': 'M4A1', '1_MG_MK43': 'MK43',
    '1_SMG_FMG9': 'FMG9', '1_Sniper_M82A3': 'M82A3', '2_Pistol_MK23': 'MK23',
    '4_Flash_Berserker': 'Flash Grenade', '4_Flash_Berserker_Fire': 'Flash Grenade',
    '4_Flash_Berserker_FireUT': 'Flash Grenade', '4_Flash_Berserker_UT': 'Flash Grenade',
    '4_Flash_Hunter': 'Flash Grenade', '4_Flash_Hunter_Fire': 'Flash Grenade',
    '4_Flash_Hunter_FireUT': 'Flash Grenade', '4_Flash_Hunter_UT': 'Flash Grenade',
    '4_Flash_M84S': 'M84 Flash Grenade', '4_Frag_M67S': 'M67 Frag Grenade', '4_Frag_M67S_CBT': 'M67 Frag Grenade',
    '4_Frag_M67_CBTS': 'M67 Frag Grenade', '4_Frag_M67_XmasS': 'M67 Frag Grenade', '4_Smoke_M18GS': 'M18 Smoke Grenade',
    '5_Equip_Take': 'Possession', 'Assault Rifle': 'Assault Rifle', 'Assault Rifle_Delta': 'Assault Rifle',
    'Assault Rifle_Elite': 'Assault Rifle', 'Assault Rifle_No_Drop': 'Assault Rifle',
    'Assault Rifle_dissolve': 'Assault Rifle', 'BasicKnife_AI': 'Knife', 'ChaffGrenade': 'Chaff Grenade',
    'ElitePoweredArmorMG': 'Powered Armor MG', 'ElitePoweredArmorMGDual': 'Powered Armor MG',
    'FlameThrower': 'Flamethrower', 'Frag Grenade': 'Frag Grenade', 'Laser': 'Laser Rifle',
    'N_Shotgun': 'Shotgun', 'N_Sniper Rifle': 'Sniper Rifle', 'Nail Gun': 'Nail Gun', 'Pistol': 'Pistol',
    'Pistol_Sniper': 'Pistol', 'PoweredArmorMG': 'Powered Armor MG', 'PoweredArmorMGDual': 'Powered Armor MG',
    'Proximity': 'Proximity Mine', 'RevFlameThrower': 'Flamethrower', 'RevML': 'Missile Launcher',
    'Semi-auto rifle': 'Semi-Auto Rifle', 'Shotgun': 'Shotgun', 'Shotgun_Clip': 'Shotgun',
    'Shotgun_Clip_Vanek': 'Shotgun', 'Shotgun_Keegan_Blur': 'Shotgun', 'Sniper Rifle': 'Sniper Rifle',
    'StickyProxBomb': 'Sticky Bomb', 'Submachinegun': 'Submachine Gun', 'Submachinegun_Delta': 'Submachine Gun',
    'Turret_Cannon': 'Turret', 'Turret_Delta': 'Turret', 'Unarmed': 'Unarmed',
}


def patch(raw):
    t = sl.unpack(raw)
    assert sl.pack(t) == raw, 'does not round-trip'
    have = {k.lower() for k in t['keys']}
    texts = {}
    added = []
    for record, text in sorted(NAMES.items()):
        key = ('I_N_' + record.replace(' ', '')).encode('ascii')
        if key.lower() in have:
            continue
        if text not in texts:
            texts[text] = len(t['texts'])
            t['texts'].append(text.encode('utf-16-le'))
        t['keys'].append(key)
        t['values'].append((texts[text], 0))
        added.append(key)
    out = sl.pack(t)
    check, old = sl.unpack(out), sl.unpack(raw)

    def entries(tab):  # key -> its (text, voice) entries in table order (some stock tables repeat keys)
        e = {}
        for k, (ti, vi) in zip(tab['keys'], tab['values']):
            e.setdefault(k, []).append((tab['texts'][ti], vi))
        return e
    new_e, old_e = entries(check), entries(old)
    for k, v in old_e.items():  # every existing key still gives its texts and voices, in order
        assert new_e[k] == v, k
    for key in added:
        assert len(new_e[key]) == 1 and new_e[key][0][0].decode('utf-16-le')
    assert check['voices'] == old['voices']
    return out, len(added)


if __name__ == '__main__':
    src, dst = sys.argv[1:3]
    data, n = patch(open(src, 'rb').read())
    open(dst, 'wb').write(data)
    print(dst, len(data), 'added', n)
