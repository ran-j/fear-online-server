class Common.ModeInfo
{
   var m_aKill;
   var m_aRound;
   var m_aTableIndex;
   var m_aUser;
   var m_bIsScenario;
   var m_bIsTeamMatch;
   var m_bGunGame;
   var m_bKoth;
   var m_nDefaultKill;
   var m_nDefaultRound;
   var m_nDefaultUser;
   var m_nGoalType;
   var m_nLimitWeapon;
   var m_nMainType;
   var m_nModeIndex;
   var m_sGoalText;
   var m_sModeName;
   function ModeInfo(nTableIndex)
   {
      this.m_nModeIndex = Globals._MultiJoin.TableMapMode[nTableIndex];
      this.m_nLimitWeapon = Globals._MultiJoin.TableLimitWeapon[nTableIndex];
      this.m_nDefaultUser = Globals._MultiJoin.TableUserDefault[nTableIndex];
      this.m_nDefaultKill = Globals._MultiJoin.TableKillDefault[nTableIndex];
      this.m_nDefaultRound = Globals._MultiJoin.TableRoundDefault[nTableIndex];
      this.m_bGunGame = Common.ModeInfo.IsGunGameRow(nTableIndex);
      this.m_bKoth = Common.ModeInfo.IsKothRow(nTableIndex);
      this.m_sModeName = Enum.GameModes.GetModeName(this.m_nModeIndex);
      if(this.m_bGunGame)
      {
         this.m_sModeName = "Gun Game";
      }
      if(this.m_bKoth)
      {
         this.m_sModeName = "King of the Hill";
      }
      this.m_nMainType = Enum.GameModes.GetMainModeType(this.m_nModeIndex);
      this.m_nGoalType = Enum.GameModes.GetGoalType(this.m_nModeIndex);
      this.m_sGoalText = Enum.GameModes.GetGoalText(this.m_nModeIndex);
      this.m_bIsTeamMatch = Enum.GameModes.IsTeamMatch(this.m_nModeIndex);
      this.m_bIsScenario = Enum.GameModes.IsScenario(this.m_nModeIndex);
      this.m_aTableIndex = new Array();
      this.m_aUser = new Array();
      this.m_aKill = new Array();
      this.m_aRound = new Array();
   }
   static function IsGunGameRow(nTableIndex)
   {
      var _loc1_ = Globals._MultiJoin.TableMapIndex[nTableIndex];
      return _loc1_ >= 8000 && _loc1_ < 9000;
   }
   static function IsKothRow(nTableIndex)
   {
      var _loc1_ = Globals._MultiJoin.TableMapIndex[nTableIndex];
      return _loc1_ >= 7000 && _loc1_ < 8000;
   }
   function GetGoalList()
   {
      switch(this.m_nGoalType)
      {
         case Enum.GameModes.GOAL_KILL:
            return this.m_aKill;
         case Enum.GameModes.GOAL_ROUND:
         case Enum.GameModes.GOAL_WINS:
            return this.m_aRound;
         default:
            return undefined;
      }
   }
   function GetDefaultGoal()
   {
      switch(this.m_nGoalType)
      {
         case Enum.GameModes.GOAL_KILL:
            return this.m_nDefaultKill;
         case Enum.GameModes.GOAL_ROUND:
         case Enum.GameModes.GOAL_WINS:
            return this.m_nDefaultRound;
         default:
            return undefined;
      }
   }
   function IsOpenMode()
   {
      var _loc2_ = 0;
      while(_loc2_ < this.m_aTableIndex.length)
      {
         if(Globals._MultiJoin.TableIsOpenMap[this.m_aTableIndex[_loc2_]])
         {
            return true;
         }
         _loc2_ = _loc2_ + 1;
      }
      return false;
   }
}
