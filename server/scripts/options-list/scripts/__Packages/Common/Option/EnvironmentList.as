class Common.Option.EnvironmentList extends MenuComponents.ZGUIList
{
   var AddControl;
   var SetAlwaysShowScrollBar;
   var UseScrollAniButton;
   var m_Clip;
   var m_Table;
   var m_aSaveList;
   var m_bListBtns;
   var m_nItemsPerPage;
   var m_nTopIdx;
   static var LOBBY_OPTION_TAKE_INVITE = 0;
   static var LOBBY_OPTION_TAKE_MATCH_INVITE = 1;
   static var GAME_OPTION_BLOOD_EFFECT = 2;
   static var GAME_OPTION_MOUSE_INVERT = 3;
   static var GAME_OPTION_SITDOWN_TOGGLE = 4;
   static var GAME_OPTION_CAMERA_PITCH = 5;
   static var GAME_OPTION_AIM_HIT = 6;
   static var GAME_OPTION_WORLDMISSION_SHOW = 7;
   static var GAME_OPTION_WORLDMISSION_NOTICE = 8;
   static var GAME_OPTION_SPRINT_TOGGLE = 9;
   static var MAX_ENVIRONMENT_LIST_NUMBER = 10;
   function EnvironmentList(mClip, fCallback_Click, fCallback_DblClick, nColumn)
   {
      super(mClip,fCallback_Click,fCallback_DblClick,nColumn);
      var _loc4_;
      var _loc3_ = 0;
      while(_loc3_ < 30)
      {
         _loc4_ = this.m_Clip["Line_" + _loc3_];
         if(_loc4_ == undefined)
         {
            break;
         }
         _loc4_.ClipIdx = _loc3_;
         _loc4_.ParentList = this;
         this.m_bListBtns.push(new Common.Option.EnvironmentButton(_loc4_,ChangeValue));
         this.AddControl(this.m_bListBtns[_loc3_]);
         this.AddControl(this.GetButton(_loc3_).m_btnLeft);
         this.AddControl(this.GetButton(_loc3_).m_btnRight);
         _loc3_ = _loc3_ + 1;
      }
      this.m_nItemsPerPage = this.m_bListBtns.length;
      this.SetAlwaysShowScrollBar(false);
      this.UseScrollAniButton();
      this.m_aSaveList = new Array();
   }
   function DeleteThis()
   {
      super.DeleteThis();
   }
   function OnUpdate_List()
   {
      super.OnUpdate_List();
   }
   function ShowItem(com, nCur)
   {
      var _loc2_;
      var _loc4_;
      if(this.m_nTopIdx < nCur && nCur <= this.m_nTopIdx + this.m_nItemsPerPage)
      {
         nCur -= this.m_nTopIdx + 1;
         if(nCur < 0)
         {
            return undefined;
         }
         _loc2_ = this.GetButton(nCur);
         _loc4_ = Common.Option.EnvironmentItem(com);
         _loc2_.m_Clip._visible = true;
         _loc2_.SetTitle(this.GetTitle(_loc4_.m_nIndex));
         _loc2_.SetValue(this.GetValue(_loc4_.m_nIndex));
      }
   }
   function AddItem(com)
   {
      super.AddItem(com);
      var _loc4_ = this.m_Table.GetItemCount();
      this.m_aSaveList.push(this.GetValue(Common.Option.EnvironmentItem(com).m_nIndex));
      this.ShowItem(com,_loc4_);
   }
   function Clear()
   {
      super.Clear();
      this.m_aSaveList = new Array();
   }
   function ShowClear()
   {
      var _loc3_;
      var _loc2_ = 0;
      while(_loc2_ < this.m_bListBtns.length)
      {
         _loc3_ = this.GetButton(_loc2_);
         _loc3_.m_Clip._visible = false;
         _loc2_ = _loc2_ + 1;
      }
   }
   function SetEnable(bEnable)
   {
      super.SetEnable(bEnable);
   }
   function SetVisible(bVisible)
   {
      super.SetVisible(bVisible);
   }
   function GetTitle(nIndex)
   {
      switch(nIndex)
      {
         case GAME_OPTION_BLOOD_EFFECT:
            return "#IDS_DISPLAY_GORE";
         case GAME_OPTION_MOUSE_INVERT:
            return "#IDS_Invert_Aim";
         case GAME_OPTION_SITDOWN_TOGGLE:
            return "#ScreenOptions_CrouchToggle";
         case GAME_OPTION_CAMERA_PITCH:
            return "#IDS_HEADBOB";
         case GAME_OPTION_AIM_HIT:
            return "#Z_Op_HitIndication";
         case GAME_OPTION_WORLDMISSION_SHOW:
            return "#Z_Op_WorldMissionShow";
         case GAME_OPTION_WORLDMISSION_NOTICE:
            return "#Z_Op_WorldMissionNotice";
         case LOBBY_OPTION_TAKE_INVITE:
            return "#Z_Op_TakeInvite";
         case GAME_OPTION_SPRINT_TOGGLE:
            return "#Z_Op_SprintToggle";
         case LOBBY_OPTION_TAKE_MATCH_INVITE:
            return "#Z_Op_TakeInviteMatch";
         default:
            return null;
      }
   }
   function GetValue(nIndex)
   {
      switch(nIndex)
      {
         case GAME_OPTION_BLOOD_EFFECT:
            return Globals._Options.Gore;
         case GAME_OPTION_MOUSE_INVERT:
            return Globals._Options.InvertYAxis;
         case GAME_OPTION_SITDOWN_TOGGLE:
            return Globals._Options.CrouchToggle;
         case GAME_OPTION_CAMERA_PITCH:
            return Globals._Options.HeadBob;
         case GAME_OPTION_AIM_HIT:
            return Globals._Options.HitIndication;
         case GAME_OPTION_WORLDMISSION_SHOW:
            return Globals._Options.WorldMissionShow;
         case GAME_OPTION_WORLDMISSION_NOTICE:
            return Globals._Options.WorldMissionNotice;
         case LOBBY_OPTION_TAKE_INVITE:
            return Globals._Options.TakeInvite;
         case GAME_OPTION_SPRINT_TOGGLE:
            return Globals._Options.Sprinttoggle;
         case LOBBY_OPTION_TAKE_MATCH_INVITE:
            return Globals._Options.TakeMatchInvite;
         default:
            return null;
      }
   }
   function SetValue(nIndex)
   {
      switch(nIndex)
      {
         case GAME_OPTION_BLOOD_EFFECT:
            if(Globals._MP)
            {
               Globals._MB.DoMenuMessageBox(Enum.MB_Type.OK,0,"#Z_Infomation","#Z_Popup_ChangeGoreInGame",Enum.MB_Response.YES,null,null);
            }
            else
            {
               Globals._Options.Gore = !Globals._Options.Gore;
            }
            break;
         case GAME_OPTION_MOUSE_INVERT:
            Globals._Options.InvertYAxis = !Globals._Options.InvertYAxis;
            break;
         case GAME_OPTION_SITDOWN_TOGGLE:
            Globals._Options.CrouchToggle = !Globals._Options.CrouchToggle;
            break;
         case GAME_OPTION_CAMERA_PITCH:
            Globals._Options.HeadBob = !Globals._Options.HeadBob;
            break;
         case GAME_OPTION_AIM_HIT:
            Globals._Options.HitIndication = !Globals._Options.HitIndication;
            break;
         case GAME_OPTION_WORLDMISSION_SHOW:
            Globals._Options.WorldMissionShow = !Globals._Options.WorldMissionShow;
            if(Globals._MP)
            {
               _root.m_GSPlaying.m_WorldMissionBoard.UpdateOptionShow();
            }
            break;
         case GAME_OPTION_WORLDMISSION_NOTICE:
            Globals._Options.WorldMissionNotice = !Globals._Options.WorldMissionNotice;
            break;
         case LOBBY_OPTION_TAKE_INVITE:
            Globals._Options.TakeInvite = !Globals._Options.TakeInvite;
            break;
         case GAME_OPTION_SPRINT_TOGGLE:
            Globals._Options.Sprinttoggle = !Globals._Options.Sprinttoggle;
            break;
         case LOBBY_OPTION_TAKE_MATCH_INVITE:
            Globals._Options.TakeMatchInvite = !Globals._Options.TakeMatchInvite;
         default:
            return;
      }
   }
   static function ChangeValue(mc)
   {
      var _loc1_ = mc._parent._parent.ParentList;
      var _loc3_ = mc._parent._parent.ClipIdx;
      var _loc2_ = _loc1_.m_nTopIdx + _loc3_;
      _loc1_.SetValue(_loc1_.GetItem(_loc2_).m_nIndex);
      _loc1_.RefreshShowItem();
      MenuLayers.CBase.UpdateProfile_NoSave();
   }
   function GetButton(nIndex)
   {
      return this.m_bListBtns[nIndex];
   }
   function GetItem(nIndex)
   {
      return Common.Option.EnvironmentItem(super.GetItem(nIndex));
   }
   function OnChanged()
   {
      var _loc2_ = 0;
      while(_loc2_ < this.m_aSaveList.length)
      {
         if(this.m_aSaveList[_loc2_] != this.GetValue(this.GetItem(_loc2_).m_nIndex))
         {
            return true;
         }
         _loc2_ = _loc2_ + 1;
      }
      return false;
   }
}
