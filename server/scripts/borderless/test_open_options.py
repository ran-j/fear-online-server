# TEST ONLY (never published): the options popup opens by itself on the video
# tab 25 s after it is created, and the Borderless tick box is clicked 6 s later,
# so the panel can be captured from inside the game.
# usage: test_open.py <exported __Packages dir> <out __Packages dir>
import os
import sys

src, out = sys.argv[1:3]
REL = 'Common/OptionPopup.as'
s = open(os.path.join(src, REL), encoding='utf-8', newline='').read()
crlf = '\r\n' in s
s = s.replace('\r\n', '\n')
old = '''      this.m_aPanel.push(new Common.Option.VideoOptionPanel(mClip.Option.OptionClip.Op_Video,"p_Video","p_Video"));
'''
new = old + '''      var self = this;
      _global.g_nTestOpen = setInterval(function()
      {
         clearInterval(_global.g_nTestOpen);
         _root.p_MPOption._visible = true;
         self.SetVisible(true);
         self.ShowOption(1,true);
         _global.g_nTestClick = setInterval(function()
         {
            clearInterval(_global.g_nTestClick);
            Globals._MM._Top = self;
            self.GetPanel(1).m_btBorderless.m_Clip.onRelease();
            _global.g_nTestClick2 = setInterval(function()
            {
               clearInterval(_global.g_nTestClick2);
               self.GetPanel(1).m_btBorderless.m_Clip.onRelease();
            },6000);
         },12000);
      },25000);
'''
assert s.count(old) == 1
s = s.replace(old, new)
dst = os.path.join(out, REL)
os.makedirs(os.path.dirname(dst), exist_ok=True)
open(dst, 'w', encoding='utf-8', newline='').write(s.replace('\n', '\r\n') if crlf else s)
print('test edit written')
