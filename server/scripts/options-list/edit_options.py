# The game options list (Options > Environment) changed the wrong setting.
#
# Common.Option.EnvironmentOptionPanel.RefreshEnvironmentList leaves the first
# entry out for an account that is not "adult", and
# Common.Option.EnvironmentList.ChangeValue then changes the option whose
# number is the row's position, not the option the row shows: every row
# changed the setting shown one row above it. The lobby now sends the adult
# flag, but the in-match menu (mp.gfx) never asks for it, so the list was
# still shifted there.
#
#  - ChangeValue takes the option from the row's item.
#  - The list always holds every option.
#
# usage: edit_options.py <exported __Packages dir> <out __Packages dir>
import os
import sys

src, out = sys.argv[1:3]


def edit(rel, pairs):
    s = open(os.path.join(src, rel), encoding='utf-8', newline='').read()
    crlf = '\r\n' in s
    s = s.replace('\r\n', '\n')
    for old, new in pairs:
        assert s.count(old) == 1, (rel, old[:60], s.count(old))
        s = s.replace(old, new)
    dst = os.path.join(out, rel)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    open(dst, 'w', encoding='utf-8', newline='').write(s.replace('\n', '\r\n') if crlf else s)


edit('Common/Option/EnvironmentList.as', [('''      var _loc2_ = _loc1_.m_nTopIdx + _loc3_;
      _loc1_.SetValue(_loc2_);
      _loc1_.RefreshShowItem();
''', '''      var _loc2_ = _loc1_.m_nTopIdx + _loc3_;
      _loc1_.SetValue(_loc1_.GetItem(_loc2_).m_nIndex);
      _loc1_.RefreshShowItem();
''')])
edit('Common/Option/EnvironmentOptionPanel.as', [('''      var _loc3_;
      if(Globals._MyInfoMgr.m_bAdult)
      {
         _loc3_ = 0;
      }
      else
      {
         _loc3_ = 1;
      }
      var _loc2_ = _loc3_;
      while(_loc2_ < Common.Option.EnvironmentList.MAX_ENVIRONMENT_LIST_NUMBER)
''', '''      var _loc2_ = 0;
      while(_loc2_ < Common.Option.EnvironmentList.MAX_ENVIRONMENT_LIST_NUMBER)
''')])
print('edited')
