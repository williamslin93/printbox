本目录下的 cjk-subset.ttf 是「文泉驿微米黑」（WenQuanYi Micro Hei）的子集字体，
仅用于 PrintBox 模板打印的文字栅格化，随二进制内嵌分发。

- 原始字体：WenQuanYi Micro Hei 0.2.0
- 上游地址：http://wenq.org/wqy2/index.cgi?MicroHei
- 许可证（双许可，任选其一）：
  * Apache License, Version 2.0
    http://www.apache.org/licenses/LICENSE-2.0
  * GNU General Public License, Version 3, with font embedding exception
    https://www.gnu.org/licenses/gpl-3.0.html
- 子集范围：ASCII + GB2312 全部汉字 + 常用中英文标点（约 7900 个码位），
  由 pyftsubset 生成（保留 TrueType glyf 轮廓，去 hinting）。

如需替换字体，设置环境变量 OP_TEMPLATE_FONT 指向任意 TrueType 轮廓（.ttf/.ttc）字体即可，
程序会优先使用该字体；注意 freetype 无法解析 CFF 轮廓的 OTF/TTC（如 Noto Sans CJK）。
