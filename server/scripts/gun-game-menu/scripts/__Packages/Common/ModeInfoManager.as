class Common.ModeInfoManager
{
   var m_aMatchModeInfo;
   var m_aModeInfo;
   function ModeInfoManager()
   {
   }
   function SetupModeInfo()
   {
      if(this.m_aModeInfo != undefined || this.m_aMatchModeInfo != undefined)
      {
         return undefined;
      }
      var _loc3_;
      this.m_aModeInfo = new Array();
      this.m_aMatchModeInfo = new Array();
      var _loc2_ = 0;
      while(_loc2_ < Globals._MultiJoin.TableMapMode.length)
      {
         if(Globals._MultiJoin.TableMapIndex[_loc2_] % 100 == 0)
         {
            _loc3_ = this.GetModeInfoByModeIndex(Globals._MultiJoin.TableMapMode[_loc2_],true);
            _loc3_ = new Common.ModeInfo(_loc2_);
            _loc3_.m_aTableIndex.push(_loc2_);
            _loc3_.m_aUser = Globals._MultiJoin.TableUser[_loc2_].split("|");
            _loc3_.m_aKill = Globals._MultiJoin.TableKill[_loc2_].split("|");
            _loc3_.m_aRound = Globals._MultiJoin.TableRound[_loc2_].split("|");
            this.m_aMatchModeInfo.push(_loc3_);
         }
         else
         {
            if(Globals._MultiJoin.TableIsMatchMap[_loc2_])
            {
               _loc3_ = this.GetModeInfoByModeIndex(Globals._MultiJoin.TableMapMode[_loc2_],true);
               if(_loc3_ != undefined)
               {
                  _loc3_.m_aTableIndex.push(_loc2_);
               }
            }
            _loc3_ = this.GetModeInfoForRow(_loc2_,false);
            if(_loc3_ != undefined)
            {
               _loc3_.m_aTableIndex.push(_loc2_);
            }
            else
            {
               _loc3_ = new Common.ModeInfo(_loc2_);
               _loc3_.m_aTableIndex.push(_loc2_);
               _loc3_.m_aUser = Globals._MultiJoin.TableUser[_loc2_].split("|");
               _loc3_.m_aKill = Globals._MultiJoin.TableKill[_loc2_].split("|");
               _loc3_.m_aRound = Globals._MultiJoin.TableRound[_loc2_].split("|");
               this.m_aModeInfo.push(_loc3_);
            }
         }
         _loc2_ = _loc2_ + 1;
      }
   }
   function GetModeInfoByModeIndex(nModeIndex, bMatch)
   {
      if(nModeIndex == undefined)
      {
         return undefined;
      }
      var _loc3_;
      var _loc2_ = 0;
      while(_loc2_ < this.GetModeCount(bMatch))
      {
         _loc3_ = this.GetModeInfoByIndex(_loc2_,bMatch);
         if(_loc3_.m_nModeIndex == nModeIndex)
         {
            return _loc3_;
         }
         _loc2_ = _loc2_ + 1;
      }
      return undefined;
   }
   function GetModeInfoForRow(nTableIndex, bMatch)
   {
      var _loc5_ = Globals._MultiJoin.TableMapMode[nTableIndex];
      if(_loc5_ == undefined)
      {
         return undefined;
      }
      if(bMatch)
      {
         return this.GetModeInfoByModeIndex(_loc5_,true);
      }
      var _loc6_ = Common.ModeInfo.IsGunGameRow(nTableIndex);
      var _loc7_ = Common.ModeInfo.IsKothRow(nTableIndex);
      var _loc3_;
      var _loc2_ = 0;
      while(_loc2_ < this.GetModeCount(false))
      {
         _loc3_ = this.GetModeInfoByIndex(_loc2_,false);
         if(_loc3_.m_nModeIndex == _loc5_ && _loc3_.m_bGunGame == _loc6_ && _loc3_.m_bKoth == _loc7_)
         {
            return _loc3_;
         }
         _loc2_ = _loc2_ + 1;
      }
      return undefined;
   }
   function GetModeInfoByIndex(nIndex, bMatch)
   {
      return !bMatch ? this.m_aModeInfo[nIndex] : this.m_aMatchModeInfo[nIndex];
   }
   function GetModeCount(bMatch)
   {
      var _loc2_ = !bMatch ? this.m_aModeInfo.length : this.m_aMatchModeInfo.length;
      return _loc2_;
   }
   function Delete()
   {
      var _loc2_;
      var _loc3_ = 0;
      while(_loc3_ < this.m_aModeInfo.length)
      {
         _loc2_ = this.m_aModeInfo[_loc3_];
         delete _loc2_.m_aTableIndex;
         delete _loc2_.m_aUser;
         delete _loc2_.m_aKill;
         delete _loc2_.m_aRound;
         _loc3_ = _loc3_ + 1;
      }
   }
   function GetModeInfoByMapIndex(nMapIndex, bMatch)
   {
      if(nMapIndex == undefined)
      {
         return undefined;
      }
      var _loc3_;
      var _loc2_;
      var _loc4_ = 0;
      while(_loc4_ < this.GetModeCount(bMatch))
      {
         _loc3_ = this.GetModeInfoByIndex(_loc4_,bMatch);
         _loc2_ = 0;
         while(_loc2_ < _loc3_.m_aTableIndex.length)
         {
            if(Globals._MultiJoin.TableMapIndex[_loc3_.m_aTableIndex[_loc2_]] == nMapIndex)
            {
               return _loc3_;
            }
            _loc2_ = _loc2_ + 1;
         }
         _loc4_ = _loc4_ + 1;
      }
      return undefined;
   }
   function GetPlayableMainMode(nMainMode, bMatch)
   {
      var _loc3_;
      var _loc2_ = 0;
      while(_loc2_ < this.GetModeCount(bMatch))
      {
         _loc3_ = this.GetModeInfoByIndex(_loc2_,bMatch);
         if(_loc3_.m_nMainType == nMainMode)
         {
            if(_loc3_.IsOpenMode())
            {
               return true;
            }
         }
         _loc2_ = _loc2_ + 1;
      }
      return false;
   }
}
