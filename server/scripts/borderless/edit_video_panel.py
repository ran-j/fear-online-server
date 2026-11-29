# Options > Video: a "Borderless Window" tick box.
#
# Common.Option.VideoOptionPanel (the same class in main.gfx and mp.gfx) gets
# a second tick box, b_Borderless (added to OptionPopup.gfx by
# add-option-clip.py). It is not a new stored setting: borderless is "Full
# Screen off at the desktop's resolution", which the engine patch
# (patch-engine.py) shows without a title bar over the whole screen.
#   ticked    = Full Screen off and the selected resolution is the desktop's
#   tick it   -> Full Screen off, the desktop's resolution selected
#   untick it -> Full Screen on
# The desktop's size comes from GameClient (_global.g_nDesktopWidth / Height,
# patch-gameclient-desktop.py; read by their bare names, because a function
# that names _global gets it in a register the compiler then reuses). Without it, or when the resolution list has no
# such entry, the box stays unticked and does nothing. In a match the
# resolution cannot be changed, so ticking it there only works when the
# desktop's resolution is already the selected one; otherwise the game's own
# "resolution cannot be changed now" message is shown.
#
# usage: edit_video_panel.py <exported __Packages dir> <out __Packages dir>
import os
import sys

src, out = sys.argv[1:3]
REL = 'Common/Option/VideoOptionPanel.as'
s = open(os.path.join(src, REL), encoding='utf-8', newline='').read()
crlf = '\r\n' in s
s = s.replace('\r\n', '\n')


def sub(old, new):
    global s
    assert s.count(old) == 1, (old[:60], s.count(old))
    s = s.replace(old, new)


sub('''   var m_btFullScreen;
''', '''   var m_btFullScreen;
   var m_btBorderless;
''')
sub('''      this.AddControl(this.m_btFullScreen);
''', '''      this.AddControl(this.m_btFullScreen);
      if(mClip.b_Borderless != undefined)
      {
         this.m_btBorderless = new MenuComponents.ZGUICheckButton(mClip.b_Borderless,OnClick_Borderless);
         this.AddControl(this.m_btBorderless);
      }
''')
sub('''      var _loc1_ = GetVideoPanel();
      _loc1_.m_bChangeFullScreenCheck = true;
   }
''', '''      var _loc1_ = GetVideoPanel();
      _loc1_.m_bChangeFullScreenCheck = true;
      _loc1_.RefreshBorderless();
   }
   static function OnClick_Borderless(mc)
   {
      var _loc1_ = GetVideoPanel();
      var _loc3_ = _loc1_.DesktopItem();
      var _loc2_ = mc.m_bCheck;
      if(_loc3_ == undefined)
      {
         _loc1_.RefreshBorderless();
         return undefined;
      }
      if(_loc2_ && Globals._MP && _loc3_.m_nMainIndex != _loc1_.m_nCurrentAppliedResolution)
      {
         Globals._MB.DoMenuMessageBox(Enum.MB_Type.OK,0,"#Z_Infomation","#Z_Popup_ResolutionChange",Enum.MB_Response.YES,null,null);
         _loc1_.RefreshBorderless();
         return undefined;
      }
      _loc1_.m_btFullScreen.SetCheckState(!_loc2_);
      Globals._Global.SetFullScreenModeOption(!_loc2_);
      Globals._Options.OnDrawFullScreen = !_loc2_;
      MenuLayers.CBase.UpdateProfile_NoSave();
      _loc1_.m_bChangeFullScreenCheck = true;
      if(_loc2_)
      {
         _loc1_.m_nCurrentAppliedResolution = _loc3_.m_nMainIndex;
         _loc1_.SetEdit(_loc3_.m_szName);
         _loc1_.UpdateResolutionSettings(_loc3_.m_szName,_loc3_.m_nMainIndex);
      }
      _loc1_.RefreshBorderless();
   }
   function DesktopItem()
   {
      var _loc6_ = g_nDesktopWidth;
      var _loc5_ = g_nDesktopHeight;
      if(_loc6_ == undefined || _loc5_ == undefined || this.m_lResolution == null)
      {
         return undefined;
      }
      var _loc3_;
      var _loc4_;
      var _loc2_ = 0;
      while(_loc2_ < this.m_lResolution.GetItemCount())
      {
         _loc3_ = MenuLayers.ZItem_Drop(this.m_lResolution.GetItem(_loc2_));
         _loc4_ = _loc3_.m_nMainIndex;
         if(Globals._Options.ResolutionWidths[_loc4_] == _loc6_ && Globals._Options.ResolutionHeights[_loc4_] == _loc5_)
         {
            return _loc3_;
         }
         if(Globals._Perf.ResolutionWidths[_loc4_] == _loc6_ && Globals._Perf.ResolutionHeights[_loc4_] == _loc5_)
         {
            return _loc3_;
         }
         _loc2_ = _loc2_ + 1;
      }
      return undefined;
   }
   function RefreshBorderless()
   {
      if(this.m_btBorderless == undefined)
      {
         return undefined;
      }
      var _loc2_ = this.DesktopItem();
      this.m_btBorderless.SetCheckState(_loc2_ != undefined && !this.m_btFullScreen.m_Clip.m_bCheck && _loc2_.m_nMainIndex == this.m_nCurrentAppliedResolution);
   }
''')
sub('''         else
         {
            this.m_btFullScreen.m_Clip.gotoAndStop(1);
         }
      }
   }
''', '''         else
         {
            this.m_btFullScreen.m_Clip.gotoAndStop(1);
         }
         this.RefreshBorderless();
      }
   }
''')
sub('''      _loc1_.m_lResolution.SetVisible(false);
      _loc1_.UpdateResolutionSettings(_loc3_,_loc2_);
   }
''', '''      _loc1_.m_lResolution.SetVisible(false);
      _loc1_.UpdateResolutionSettings(_loc3_,_loc2_);
      _loc1_.RefreshBorderless();
   }
''')
sub('''      this.m_lResolution.AddItem(_loc2_);
      this.m_lResolution.OnUpdate_List();
   }
''', '''      this.m_lResolution.AddItem(_loc2_);
      this.m_lResolution.OnUpdate_List();
      this.RefreshBorderless();
   }
''')
sub('''         this.m_nCurrentAppliedResolution = Globals._Options.ResolutionIndex;
      }
   }
''', '''         this.m_nCurrentAppliedResolution = Globals._Options.ResolutionIndex;
      }
      this.RefreshBorderless();
   }
''')
sub('''      this.m_btFullScreen.m_Clip.m_bCheck = Globals._Options.OnDrawFullScreen;
      super.SetOpen();
''', '''      this.m_btFullScreen.m_Clip.m_bCheck = Globals._Options.OnDrawFullScreen;
      this.RefreshBorderless();
      super.SetOpen();
''')
dst = os.path.join(out, REL)
os.makedirs(os.path.dirname(dst), exist_ok=True)
open(dst, 'w', encoding='utf-8', newline='').write(s.replace('\n', '\r\n') if crlf else s)
print('edited', REL)
