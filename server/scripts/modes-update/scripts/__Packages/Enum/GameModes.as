class Enum.GameModes
{
   static var SINGLE = 0;
   static var ARMORED_FRONT = 1;
   static var DEMOLITION = 2;
   static var Knife = 3;
   static var Runaway = 4;
   static var TEAM_DEATH_MATCH = 5;
   static var GHOST = 6;
   static var PVE = 7;
   static var ZOMBIEMODE = 8;
   static var FREE_FOR_ALL = 9;
   static var TUTORIAL = 98;
   static var MAIN_ORIGINAL = 0;
   static var MAIN_FEAR = 1;
   static var GOAL_NONE = 0;
   static var GOAL_KILL = 1;
   static var GOAL_ROUND = 2;
   static var GOAL_WINS = 3;
   function GameModes()
   {
   }
   static function GetHighGroupModeList()
   {
      var _loc1_ = new Array();
      _loc1_.push(ARMORED_FRONT);
      _loc1_.push(DEMOLITION);
      _loc1_.push(Knife);
      _loc1_.push(TEAM_DEATH_MATCH);
      _loc1_.push(GHOST);
      _loc1_.push(PVE);
      _loc1_.push(ZOMBIEMODE);
      return _loc1_;
   }
   static function GetModeName(nModeIndex)
   {
      if(nModeIndex == FREE_FOR_ALL)
      {
         return "Free for All";
      }
      if(nModeIndex == undefined)
      {
         return "";
      }
      var _loc1_ = Globals._Global.Localize("Z_Mode_" + GetDisplayName(nModeIndex));
      return _loc1_;
   }
   static function IsFreeForAllMatch()
   {
      return Globals._Player.CurModeIndex == FREE_FOR_ALL || Globals._Player.CurModeDisPlay == "FreeForAll";
   }
   static function GetModeDisplayText(sModeDisplay)
   {
      if(sModeDisplay == "FreeForAll")
      {
         return GetModeName(FREE_FOR_ALL);
      }
      if(sModeDisplay == "GunGame")
      {
         return "Gun Game";
      }
      if(sModeDisplay == "KingOfTheHill")
      {
         return "King of the Hill";
      }
      return "#Z_Mode_" + sModeDisplay;
   }
   static function IsScenario(nModeIndex)
   {
      if(nModeIndex == PVE || nModeIndex == Runaway)
      {
         return true;
      }
      return false;
   }
   static function GetDisplayName(nModeIndex)
   {
      if(nModeIndex == FREE_FOR_ALL)
      {
         return "FreeForAll";
      }
      var _loc1_ = "";
      switch(nModeIndex)
      {
         case ARMORED_FRONT:
            _loc1_ = "TeamControlPoint";
            break;
         case DEMOLITION:
            _loc1_ = "Demolition";
            break;
         case TEAM_DEATH_MATCH:
            _loc1_ = "TeamDeathMatch";
            break;
         case GHOST:
            _loc1_ = "Ghost";
            break;
         case PVE:
            _loc1_ = "Scenario";
            break;
         case ZOMBIEMODE:
            _loc1_ = "Rag";
            break;
         case Knife:
            _loc1_ = "Knife";
            break;
         case Runaway:
            _loc1_ = "Runaway";
      }
      return _loc1_;
   }
   static function IsUsedMission(nModeIndex)
   {
      if(nModeIndex == ARMORED_FRONT || nModeIndex == DEMOLITION || nModeIndex == GHOST)
      {
         return true;
      }
      return false;
   }
   static function GetMissionTitle(nModeIndex)
   {
      var _loc1_ = "";
      switch(nModeIndex)
      {
         case ARMORED_FRONT:
            _loc1_ = "#Z_Mission_Armored";
            break;
         case DEMOLITION:
            _loc1_ = "#Z_Mission_Demolition";
            break;
         case GHOST:
            _loc1_ = "#Z_Score";
      }
      return _loc1_;
   }
   static function GetMaxPlayerCount(nModeIndex)
   {
      var _loc1_ = 16;
      switch(nModeIndex)
      {
         case GHOST:
            _loc1_ = 8;
            break;
         case PVE:
         case Runaway:
            _loc1_ = 4;
      }
      return _loc1_;
   }
   static function IsTeamMatch(nModeIndex)
   {
      if(nModeIndex == ARMORED_FRONT || nModeIndex == DEMOLITION || nModeIndex == TEAM_DEATH_MATCH || nModeIndex == ZOMBIEMODE || nModeIndex == Knife)
      {
         return true;
      }
      return false;
   }
   static function GetMainModeType(nModeIndex)
   {
      if(nModeIndex == FREE_FOR_ALL)
      {
         return MAIN_ORIGINAL;
      }
      var _loc1_;
      switch(nModeIndex)
      {
         case DEMOLITION:
         case TEAM_DEATH_MATCH:
         case Knife:
            _loc1_ = MAIN_ORIGINAL;
            break;
         case ARMORED_FRONT:
         case GHOST:
         case ZOMBIEMODE:
         case PVE:
         case Runaway:
            _loc1_ = MAIN_FEAR;
      }
      return _loc1_;
   }
   static function IsUsePerk(nModeIndex)
   {
      return true;
   }
   static function IsUseThirdView(nModeIndex)
   {
      switch(nModeIndex)
      {
         case DEMOLITION:
         case PVE:
         case Runaway:
            return true;
         default:
            return false;
      }
   }
   static function GetGoalType(nModeIndex)
   {
      if(nModeIndex == FREE_FOR_ALL)
      {
         return GOAL_KILL;
      }
      var _loc1_;
      switch(nModeIndex)
      {
         case ARMORED_FRONT:
         case GHOST:
            _loc1_ = GOAL_NONE;
            break;
         case TEAM_DEATH_MATCH:
         case Knife:
         case ZOMBIEMODE:
            _loc1_ = GOAL_KILL;
            break;
         case PVE:
         case Runaway:
            _loc1_ = GOAL_ROUND;
            break;
         case DEMOLITION:
            _loc1_ = GOAL_WINS;
      }
      return _loc1_;
   }
   static function GetGoalText(nModeIndex)
   {
      if(nModeIndex == FREE_FOR_ALL)
      {
         return "Z_GoalKill";
      }
      var _loc1_ = "";
      switch(nModeIndex)
      {
         case ARMORED_FRONT:
            _loc1_ = "Z_Sieze";
            break;
         case GHOST:
            _loc1_ = "Z_GoalGhostKing";
            break;
         case TEAM_DEATH_MATCH:
         case Knife:
         case ZOMBIEMODE:
            _loc1_ = "Z_GoalKill";
            break;
         case PVE:
         case Runaway:
            _loc1_ = "Z_GoalRounds";
            break;
         case DEMOLITION:
            _loc1_ = "Z_GoalWins";
      }
      return _loc1_;
   }
   static function GetGoalCountText(nType, nCount, sText)
   {
      if(nType == undefined || nType != GOAL_NONE && nCount == undefined || sText == undefined)
      {
         return "";
      }
      var _loc1_ = "";
      switch(nType)
      {
         case GOAL_NONE:
            _loc1_ = Globals._Global.Localize(sText);
            break;
         case GOAL_KILL:
         case GOAL_ROUND:
            _loc1_ = Globals._Multi.SetStringFormat_KB(sText,nCount.toString());
            break;
         case GOAL_WINS:
            _loc1_ = Globals._Multi.SetStringFormatArray(sText,new Array(nCount,(nCount - 1) * 2));
      }
      return _loc1_;
   }
   static function IsUseBombPlace(nModeIndex)
   {
      if(nModeIndex == DEMOLITION)
      {
         return true;
      }
      return false;
   }
}
