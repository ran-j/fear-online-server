# The in-room options popup lists every open mode (it was built to, then
# pinned to the room's own mode by nONEMODE = true). Match rooms keep the
# single mode. usage: edit_popup.py <exported ChangeRoomOptionPopup.as> <out>
import sys

src, out = sys.argv[1:3]
s = open(src, encoding='utf-8', newline='').read()
crlf = '\r\n' in s
s = s.replace('\r\n', '\n')


def sub(old, new, count=1):
    global s
    assert s.count(old) == count, (old[:70], s.count(old))
    s = s.replace(old, new)


sub('''   var m_btnPWCheck;
''', '''   var m_bOneMode;
   var m_btnPWCheck;
''')
sub('''         this.m_iRoom.m_iMode = iRoom.m_iMode;
         this.m_iRoom.m_bMatch = iRoom.m_bMatch;
''', '''         this.m_iRoom.m_iMode = iRoom.m_iMode;
         this.m_iRoom.m_bMatch = iRoom.m_bMatch;
         this.m_bOneMode = iRoom.m_bMatch == true;
''')
sub('''         this.m_mgrMainMode.GetTabComponent(iRoom.m_iMode.m_nMainType != Enum.GameModes.MAIN_ORIGINAL ? Enum.GameModes.MAIN_ORIGINAL : Enum.GameModes.MAIN_FEAR).SetVisible(false);
         if(!nONEMODE)
         {
            this.ClickModeTabByModeIndex(Globals._MultiJoin.TableMapMode[iRoom.m_nTableIndex]);
         }
''', '''         _loc4_ = iRoom.m_iMode.m_nMainType != Enum.GameModes.MAIN_ORIGINAL ? Enum.GameModes.MAIN_ORIGINAL : Enum.GameModes.MAIN_FEAR;
         this.m_mgrMainMode.GetTabComponent(_loc4_).SetVisible(!this.m_bOneMode && Globals._Menu.m_mgrModeInfo.GetPlayableMainMode(_loc4_,iRoom.m_bMatch));
         if(!this.m_bOneMode)
         {
            this.ClickModeTabByModeInfo(iRoom.m_iMode);
         }
''')
sub('''      this.m_mgrMode.ButtonLength = 0;
      if(nONEMODE)
      {
''', '''      this.m_mgrMode.ButtonLength = 0;
      if(this.m_bOneMode)
      {
''')
sub('''   function ClickModeTabByModeIndex(nMode)
''', '''   function ClickModeTabByModeInfo(iMode)
   {
      var _loc3_;
      var _loc2_ = 0;
      while(_loc2_ < this.m_mgrMode.ButtonLength)
      {
         _loc3_ = Common.ModeTabItem(this.m_mgrMode.GetItem(_loc2_));
         if(_loc3_.m_iModeInfo.m_nModeIndex == iMode.m_nModeIndex && _loc3_.m_iModeInfo.m_bGunGame == iMode.m_bGunGame && _loc3_.m_iModeInfo.m_bKoth == iMode.m_bKoth)
         {
            if(_loc3_.m_nIndex != this.m_mgrMode.SelectIndex)
            {
               this.m_mgrMode.ClickButton(_loc3_.m_nIndex);
            }
            break;
         }
         _loc2_ += 1;
      }
   }
   function ClickModeTabByModeIndex(nMode)
''')
open(out, 'w', encoding='utf-8', newline='').write(s.replace('\n', '\r\n') if crlf else s)
print('edited')
