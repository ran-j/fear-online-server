class Common.Option.EnvironmentOptionPanel extends Common.Option.OptionPanel
{
   var AddControl;
   var AddSlider;
   var GetClip;
   var IsInClip;
   var m_Clip;
   var m_Sensitivity;
   var m_btnEnvironmentDefault;
   var m_btnSensitivityDefault;
   var m_lEnvironment;
   function EnvironmentOptionPanel(mClip, sPanelType, sName, nParent)
   {
      super(mClip);
      this.m_Clip = mClip;
      this.m_Sensitivity = new MenuComponents.ZGUIHorizontalSlider(mClip.Aim_Control,cb_SensitivityAim,MenuComponents.ZGUIHorizontalSlider.ComputeToValue);
      this.AddControl(this.m_Sensitivity);
      this.m_btnSensitivityDefault = new MenuComponents.ZGUIAniButton(mClip.Sensitivity_Defaults);
      this.m_btnSensitivityDefault.SetVisible(false);
      this.AddControl(this.m_btnSensitivityDefault);
      this.m_btnEnvironmentDefault = new MenuComponents.ZGUIAniButton(mClip.GameOption_Defaults,cb_ConfirmRestoreDefaults,"b_Default","b_Default");
      this.AddControl(this.m_btnEnvironmentDefault);
      this.m_lEnvironment = new Common.Option.EnvironmentList(this.m_Clip.EOption,null,null,1);
      this.AddControl(this.m_lEnvironment);
      this.AddSlider(this.m_Sensitivity);
   }
   function SetVisible(bVisible)
   {
      super.SetVisible(bVisible);
   }
   static function cb_SensitivityAim(nValue)
   {
      Globals._Options.AimSensitivity = nValue;
      MenuLayers.CBase.UpdateProfile_NoSave();
   }
   function ApplyCurrentValues()
   {
      this.m_Sensitivity.SetValue(Globals._Options.AimSensitivity);
   }
   static function cb_ConfirmRestoreDefaults(comp)
   {
      if(comp != null)
      {
         Globals._MB.DoMenuMessageBox(Enum.MB_Type.YESNO,0,"#IDS_Restore_Defaults","#IDS_Restore_Defaults_Control",Enum.MB_Response.YES,cb_RestoreDefaults,null);
      }
   }
   static function cb_RestoreDefaults(comp, nResponse)
   {
      var _loc2_ = Globals._MM._Top;
      var _loc1_;
      if(nResponse == Enum.MB_Response.YES)
      {
         Globals._Options.RestoreDefaults_Control();
         Globals._Options.RestoreDefaults_Game();
         Globals._Options.GetOptions();
         _loc1_ = GetEnvironmentPanel();
         _loc1_.ApplyCurrentValues();
         _loc1_.RefreshEnvironmentList();
      }
   }
   function OnUpdate_Panel()
   {
      if(this.m_lEnvironment != null && !Globals._MP)
      {
         this.m_lEnvironment.OnUpdate_List();
      }
   }
   function DeleteThis()
   {
      this.m_btnSensitivityDefault = null;
      this.m_btnEnvironmentDefault = null;
      this.m_Sensitivity.DeleteThis();
      if(this.m_lEnvironment != null)
      {
         this.m_lEnvironment.DeleteThis();
      }
      super.DeleteThis();
   }
   function HandleAux06()
   {
      var _loc4_;
      var _loc3_;
      var _loc2_;
      _loc4_ = this.GetClip()._xmouse;
      _loc3_ = this.GetClip()._ymouse;
      if(Globals._Multi.CursorInClip(this.m_Sensitivity.GetClip()))
      {
         this.m_Sensitivity.HandleRight();
      }
      else if(this.IsInClip(this.m_Clip.EOption,_loc4_,_loc3_))
      {
         _loc2_ = this.m_lEnvironment.m_Clip.ScrollBar.b_ScrollUp;
         if(_loc2_.ParentList.m_nTopIdx < 0)
         {
            return undefined;
         }
         if(_loc2_.ParentList.m_nTopIdx > 0)
         {
            _loc2_.ParentList.m_nTopIdx -= _loc2_.ParentList.m_nColumn;
         }
         _loc2_.ParentList.UpdateView_ScrollGrip(false);
      }
   }
   function HandleAux07()
   {
      var _loc4_;
      var _loc3_;
      var _loc2_;
      _loc4_ = this.GetClip()._xmouse;
      _loc3_ = this.GetClip()._ymouse;
      if(Globals._Multi.CursorInClip(this.m_Sensitivity.GetClip()))
      {
         this.m_Sensitivity.HandleLeft();
      }
      else if(this.IsInClip(this.m_Clip.EOption,_loc4_,_loc3_))
      {
         _loc2_ = this.m_lEnvironment.m_Clip.ScrollBar.b_ScrollDown;
         if(_loc2_.ParentList.GetItemCount() - _loc2_.ParentList.m_nItemsPerPage <= _loc2_.ParentList.m_nTopIdx)
         {
            return undefined;
         }
         _loc2_.ParentList.m_nTopIdx += _loc2_.ParentList.m_nColumn;
         _loc2_.ParentList.UpdateView_ScrollGrip(false);
      }
   }
   function RefreshEnvironmentList()
   {
      this.m_lEnvironment.Clear();
      var _loc2_ = 0;
      while(_loc2_ < Common.Option.EnvironmentList.MAX_ENVIRONMENT_LIST_NUMBER)
      {
         this.m_lEnvironment.AddItem(new Common.Option.EnvironmentItem(_loc2_));
         _loc2_ = _loc2_ + 1;
      }
   }
   static function GetEnvironmentPanel()
   {
      return Common.OptionPopup.GetOptionPopup().m_aPanel[Common.OptionPopup.STATE_ENVIRONMENT];
   }
   function ResetPointer()
   {
   }
   function SetOpen()
   {
      this.ApplyCurrentValues();
      this.RefreshEnvironmentList();
      this.m_lEnvironment.ResetParentList();
      this.m_lEnvironment.InitializeScrollBar();
      this.m_lEnvironment.OnUpdate_List();
      super.SetOpen();
   }
   function OnChanged()
   {
      if(super.OnChanged())
      {
         true;
      }
      return this.m_lEnvironment.OnChanged();
   }
}
