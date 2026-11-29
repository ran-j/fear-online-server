class OutGame.WaitRoom.ChangeRoomOptionPopup extends Common.RoomOptionPanel
{
   var m_bOneMode;
   var m_btnPWCheck;
   var m_iPassword;
   var m_iRoom;
   var m_iRoomName;
   var m_lGoal;
   var m_lMap;
   var m_lUser;
   var m_mcMap;
   var m_mgr3ViewUse;
   var m_mgrDeadChat;
   var m_mgrIntrusion;
   var m_mgrMainMode;
   var m_mgrMode;
   var m_mgrPerkUse;
   var m_mgrTeamBalance;
   var m_tfObject;
   var m_tfPopupTitle;
   static var nONEMODE = true;
   function ChangeRoomOptionPopup(mClip, sName)
   {
      super(mClip,sName);
      this.m_tfPopupTitle.text = "#Z_ROption";
   }
   function SetVisible(bVisible, iRoom)
   {
      super.SetVisible(bVisible);
      var _loc5_;
      var _loc4_;
      if(bVisible)
      {
         this.m_iRoom.m_iMode = iRoom.m_iMode;
         this.m_iRoom.m_bMatch = iRoom.m_bMatch;
         this.m_bOneMode = iRoom.m_bMatch == true;
         this.m_iRoomName.GetInputField().text = iRoom.m_sName;
         if(this.m_btnPWCheck.m_Clip.m_bCheck == (iRoom.m_sPassword == ""))
         {
            this.m_btnPWCheck.m_Clip.onRelease();
         }
         this.m_iPassword.GetInputField().text = iRoom.m_sPassword;
         _loc5_ = Globals._Menu.m_mgrModeInfo.GetPlayableMainMode(iRoom.m_iMode.m_nMainType,iRoom.m_bMatch);
         if(!_loc5_)
         {
            Globals._Multi.AlarmMessagePopup_SH("#Z_Error_" + Enum.ErrorCode.CHANGE_MAP_DOES_NOT_EXIST);
            return undefined;
         }
         this.m_mgrMainMode.SetVisible(true);
         this.m_mgrMainMode.ClickButton(iRoom.m_iMode.m_nMainType);
         _loc4_ = iRoom.m_iMode.m_nMainType != Enum.GameModes.MAIN_ORIGINAL ? Enum.GameModes.MAIN_ORIGINAL : Enum.GameModes.MAIN_FEAR;
         this.m_mgrMainMode.GetTabComponent(_loc4_).SetVisible(!this.m_bOneMode && Globals._Menu.m_mgrModeInfo.GetPlayableMainMode(_loc4_,iRoom.m_bMatch));
         if(!this.m_bOneMode)
         {
            this.ClickModeTabByModeInfo(iRoom.m_iMode);
         }
         this.m_mgrTeamBalance.ClickButton(!iRoom.m_bTeamBalance ? Common.RoomOptionPanel.TAB_OFF : Common.RoomOptionPanel.TAB_ON);
         this.m_mgrIntrusion.ClickButton(!iRoom.m_bIntrusion ? Common.RoomOptionPanel.TAB_OFF : Common.RoomOptionPanel.TAB_ON);
         this.m_mgrDeadChat.ClickButton(!iRoom.m_bDeadChat ? Common.RoomOptionPanel.TAB_OFF : Common.RoomOptionPanel.TAB_ON);
         this.m_mgrPerkUse.ClickButton(!iRoom.m_bPerkUse ? Common.RoomOptionPanel.TAB_OFF : Common.RoomOptionPanel.TAB_ON);
         this.m_mgr3ViewUse.ClickButton(!iRoom.m_b3ViewUse ? Common.RoomOptionPanel.TAB_OFF : Common.RoomOptionPanel.TAB_ON);
         this.m_iRoom.m_nMap = iRoom.m_nMap;
         this.m_iRoom.m_nUser = iRoom.m_nUser;
         this.m_iRoom.m_nKill = iRoom.m_nKill;
         this.m_iRoom.m_nRound = iRoom.m_nRound;
         this.m_iRoom.m_nIndex = iRoom.m_nIndex;
         this.m_iRoom.m_nHost = iRoom.m_nHost;
         this.m_iRoom.m_nTableIndex = iRoom.m_nTableIndex;
         this.m_iRoom.m_bPerkUse = iRoom.m_bPerkUse;
         this.m_lUser.m_btnTop.SetText(!iRoom.m_iMode.m_bIsTeamMatch ? iRoom.m_nUser.toString() : iRoom.m_nUser / 2 + " vs " + iRoom.m_nUser / 2);
         if(this.m_lGoal.m_btnTop.GetClip()._visible)
         {
            _loc4_ = Enum.GameModes.GetGoalCountText(iRoom.m_iMode.m_nGoalType,iRoom.GetGoal(),iRoom.m_iMode.m_sGoalText);
            this.m_lGoal.m_btnTop.SetText(_loc4_);
            this.m_tfObject.text = _loc4_;
         }
         this.m_lMap.m_nSelIdx = this.m_iRoom.m_nTableIndex;
         this.m_mcMap.gotoAndStop(Globals._MultiJoin.TableMapDisplayName[this.m_iRoom.m_nTableIndex]);
         this.m_iRoomName.HandleSelect();
      }
   }
   function MainMode_Callback(nIndex)
   {
      if(!this.RefreshModeList(nIndex))
      {
         this.SetVisible(false);
         Globals._Multi.AlarmMessagePopup_SH("#Z_Error_" + Enum.ErrorCode.CHANGE_MAP_DOES_NOT_EXIST);
         return undefined;
      }
      this.m_mgrMode.ClickButton(0);
   }
   function RefreshModeList(nIndex)
   {
      var _loc4_ = 0;
      var _loc6_;
      var _loc5_;
      var _loc3_;
      this.m_mgrMode.ButtonLength = 0;
      if(this.m_bOneMode)
      {
         _loc3_ = this.m_iRoom.m_iMode;
         if(_loc3_ == undefined)
         {
            return false;
         }
         if(!_loc3_.IsOpenMode())
         {
            return false;
         }
         _loc5_ = this.m_mgrMode.GetTabComponent(_loc4_);
         _loc5_.SetVisible(true);
         _loc6_ = Common.ModeTabItem(this.m_mgrMode.GetItem(_loc4_));
         _loc6_.m_iModeInfo = _loc3_;
         _loc5_.SetText(_loc6_.m_iModeInfo.m_sModeName);
         return true;
      }
      var _loc2_ = 0;
      while(_loc2_ < Globals._Menu.m_mgrModeInfo.GetModeCount(this.m_iRoom.m_bMatch))
      {
         _loc3_ = Globals._Menu.m_mgrModeInfo.GetModeInfoByIndex(_loc2_,this.m_iRoom.m_bMatch);
         if(nIndex == _loc3_.m_nMainType)
         {
            if(_loc3_.IsOpenMode())
            {
               _loc5_ = this.m_mgrMode.GetTabComponent(_loc4_);
               _loc5_.SetVisible(true);
               _loc6_ = Common.ModeTabItem(this.m_mgrMode.GetItem(_loc4_));
               _loc6_.m_iModeInfo = _loc3_;
               _loc5_.SetText(_loc6_.m_iModeInfo.m_sModeName);
               _loc4_ += 1;
            }
         }
         _loc2_ += 1;
      }
      return this.m_mgrMode.ButtonLength > 0;
   }
   function ClickModeTabByModeInfo(iMode)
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
   {
      var _loc3_;
      var _loc2_ = 0;
      while(_loc2_ < this.m_mgrMode.ButtonLength)
      {
         _loc3_ = Common.ModeTabItem(this.m_mgrMode.GetItem(_loc2_));
         if(_loc3_.m_iModeInfo.m_nModeIndex == nMode)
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
   function Ok_Callback(mc)
   {
      var _loc5_ = Globals._MM._Layers[Enum.LayerId.ZPAGE_GAMEROOM];
      var _loc4_;
      var _loc3_;
      if(!Globals._Multi.IsStreamingFinishbyMap(this.m_iRoom.m_nMap))
      {
         return undefined;
      }
      _loc4_ = this.m_iRoomName.GetInputField().text;
      _loc3_ = this.m_iPassword.GetInputField().text;
      var _loc2_ = 0;
      while(_loc2_ < _loc3_.length)
      {
         if(_loc3_.charAt(_loc2_) == "#" || _loc3_.charAt(_loc2_) == " ")
         {
            Globals._ErrorCodeMgr.ShowErrorPopup_SH(60013);
            return undefined;
         }
         _loc2_ += 1;
      }
      var _loc6_;
      if(!_loc5_.p_Player.CheckModifyUserLimit(this.m_iRoom.m_nUser))
      {
         _loc6_ = new LokiMultiplayerJoinEvents();
         _loc6_.DisplayError_SH(54004);
         return undefined;
      }
      Globals._Multi.RoomMapOptionChange(_loc4_,_loc3_,this.m_iRoom.m_nUser,this.m_iRoom.m_nMap,this.m_iRoom.m_nKill,this.m_iRoom.m_nRound,!this.m_iRoom.m_bMatch ? Enum.Room.TYPE_NORMAL : Enum.Room.TYPE_MATCH,this.m_iRoom.m_bTeamBalance,this.m_iRoom.m_bIntrusion,false,this.m_iRoom.m_bDeadChat,this.m_iRoom.m_bPerkUse,this.m_iRoom.m_b3ViewUse);
   }
   function Cancel_Callback(mc)
   {
      var _loc1_ = Globals._MM._Layers[Enum.LayerId.ZPAGE_GAMEROOM];
      Common.RoomOptionPanel.GetRoomOptionPanel().SetVisible(false);
      _loc1_.SetEnable_Page(true);
   }
}
