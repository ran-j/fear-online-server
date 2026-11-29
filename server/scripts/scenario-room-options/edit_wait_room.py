# Room Options in a scenario room (main.gfx, the lobby menu).
#
# The stock wait room greys the "Room Options" button out whenever the room's
# mode is a scenario (Enum.GameModes.IsScenario: PVE and Runaway), in two
# places: OutGame.WaitRoom.RoomInfoPanel.SetChangeRoomInfo and
# OutGame.WaitRoom.WaitRoomPage.SetEnable_Page. A scenario room's leader could
# not pick another scenario (or any other mode) without leaving and making a
# new room; the lobby never even got a request. Everything behind the button
# already handles it: the options popup lists every mode (modes-update),
# MyRoomUpdate_Success redraws the room when the scenario flag changes, and
# the lobby's room setting handler moves the roster.
#
#  - The button is only greyed out in clan match rooms now.
#  - MyRoomUpdate_Success also sets the mission panel up again when the map
#    changed while the room is on screen (it was only set on entering the
#    room, so after a change it still described the first map).
#  - PlayerListPanel.SetPVESynopsis names the room by the map's hundreds
#    digit (2 scenario, 3 sub mission, 4 Run Away) and leaves the subtitle
#    alone for the open scenario maps (704, 729: digit 7). With the button
#    open, a room that went from Fire Storm to one of those kept saying
#    "Run Away": MyRoomUpdate_Success now writes "Scenario" for any other
#    digit. Done there and not in PlayerListPanel because that class still has
#    the original compiler's code; the two classes edited here were already
#    rebuilt by FFDec, so only the changed functions differ.
#
# usage: edit_wait_room.py <exported __Packages dir> <out __Packages dir>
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


edit('OutGame/WaitRoom/RoomInfoPanel.as', [('''      var _loc3_ = !iRoom.m_iMode.m_bIsScenario && !iRoom.m_bMatch;
''', '''      var _loc3_ = !iRoom.m_bMatch;
''')])
edit('OutGame/WaitRoom/WaitRoomPage.as', [('''         _loc4_ = !bEnable ? false : !this.m_iRoom.m_iMode.m_bIsScenario && !this.m_iRoom.m_bMatch;
''', '''         _loc4_ = !bEnable ? false : !this.m_iRoom.m_bMatch;
'''), ('''      var _loc19_ = this.m_iRoom.m_bIsMeHost;
      this.m_iRoom.ChangeRoomOption(sRoomName,sPassword,nUserMax,nMapIdx,nMapKill,nRound,bTeamBal,bIntrusion,nRoomIdx,nLeaderIdx,bIsGameStarted,bDeathChat,nRoomType,bPerkUse,b3View);
''', '''      var _loc19_ = this.m_iRoom.m_bIsMeHost;
      var _loc20_ = this.m_iRoom.m_nMap;
      this.m_iRoom.ChangeRoomOption(sRoomName,sPassword,nUserMax,nMapIdx,nMapKill,nRound,bTeamBal,bIntrusion,nRoomIdx,nLeaderIdx,bIsGameStarted,bDeathChat,nRoomType,bPerkUse,b3View);
      if(this.m_bInWaitRoom && _loc20_ != undefined && _loc20_ != this.m_iRoom.m_nMap)
      {
         this.m_btnMissionDesc.SetVisible(this.pp_MissionDesc.SetMission(this.m_iRoom.m_iMode.m_nModeIndex,this.m_iRoom.m_nMap,this.m_iRoom.m_bMatch));
      }
'''), ('''      if(this.m_iRoom.m_iMode.m_bIsScenario)
      {
         this.p_Player.SetPVESynopsis(Globals._MultiJoin.TableMapDisplayName[this.m_iRoom.m_nTableIndex]);
      }
''', '''      var _loc21_;
      if(this.m_iRoom.m_iMode.m_bIsScenario)
      {
         this.p_Player.SetPVESynopsis(Globals._MultiJoin.TableMapDisplayName[this.m_iRoom.m_nTableIndex]);
         _loc21_ = int(this.m_iRoom.m_nMap / 100) % 10;
         if(_loc21_ != 2 && _loc21_ != 3 && _loc21_ != 4)
         {
            this.p_Player.m_Clip.room_subTitle.TxtClip.Txt.text = "#Z_Mode_Scenario";
         }
      }
''')])
print('edited')
