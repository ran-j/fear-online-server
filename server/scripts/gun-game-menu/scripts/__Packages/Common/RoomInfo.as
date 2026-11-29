class Common.RoomInfo
{
   var m_b3ViewUse;
   var m_bDeadChat;
   var m_bIntrusion;
   var m_bIsMeHost;
   var m_bIsPlaying;
   var m_bMatch;
   var m_bPerkUse;
   var m_bTeamBalance;
   var m_iMode;
   var m_nHost;
   var m_nIndex;
   var m_nKill;
   var m_nMap;
   var m_nMyIndex;
   var m_nRoomType;
   var m_nRound;
   var m_nTableIndex;
   var m_nUser;
   var m_sName;
   var m_sPassword;
   function RoomInfo()
   {
   }
   function SetModeItem(iMode)
   {
      this.m_iMode = iMode;
      this.m_nTableIndex = iMode.m_aTableIndex[0];
      this.m_nMap = Globals._MultiJoin.TableMapIndex[iMode.m_aTableIndex[0]];
      this.m_nUser = iMode.m_nDefaultUser;
      this.m_nKill = iMode.m_nDefaultKill;
      this.m_nRound = iMode.m_nDefaultRound;
   }
   function ChangeRoomOption(sRoomName, sPassword, nUserMax, nMapIdx, nMapKill, nRound, bTeamBal, bIntrusion, nRoomIdx, nLeaderIdx, bIsGameStarted, bDeathChat, nRoomType, bPerkUse, b3View)
   {
      this.m_sName = sRoomName;
      this.m_sPassword = sPassword;
      this.m_nUser = nUserMax;
      this.m_nMap = nMapIdx;
      this.m_nKill = nMapKill;
      this.m_nRound = nRound;
      this.m_bTeamBalance = bTeamBal;
      this.m_bIntrusion = bIntrusion;
      this.m_bDeadChat = bDeathChat;
      this.m_bPerkUse = bPerkUse;
      this.m_nIndex = nRoomIdx;
      this.m_nHost = nLeaderIdx;
      this.m_bIsPlaying = bIsGameStarted;
      this.m_nRoomType = nRoomType;
      this.m_bMatch = this.m_nRoomType == Enum.Room.TYPE_MATCH;
      this.m_nTableIndex = Globals._MapTableMgr.GetMapTableIndexByMapIndex(this.m_nMap,true);
      this.m_iMode = Globals._Menu.m_mgrModeInfo.GetModeInfoForRow(this.m_nTableIndex,this.m_bMatch);
      if(this.m_nMyIndex == undefined)
      {
         this.m_nMyIndex = Globals._Menu.MyUserIndex;
      }
      this.m_bIsMeHost = this.m_nMyIndex == this.m_nHost;
      this.m_b3ViewUse = b3View;
   }
   function GetGoal()
   {
      switch(this.m_iMode.m_nGoalType)
      {
         case Enum.GameModes.GOAL_KILL:
            return this.m_nKill;
         case Enum.GameModes.GOAL_ROUND:
         case Enum.GameModes.GOAL_WINS:
            return this.m_nRound;
         default:
            return undefined;
      }
   }
   function SetMyIndex(nMyIndex)
   {
      this.m_nMyIndex = nMyIndex;
      this.m_bIsMeHost = this.m_nMyIndex == this.m_nHost;
   }
}
