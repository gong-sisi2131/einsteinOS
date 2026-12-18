/-
南宁麻将(微乐)自己手牌区坐标计算 —— 只做几何计算,不发送任何输入。
mj_layout (majiang_artifacts: mj_layout.py, mj_layout/main.go) in Lean 4, function for function.

依据: games/mj_common/game.js (已解包美化) 里的
  - DesignResolution.initDesignResolution : 适配策略
  - HandCardKit.getHandCardScale          : 手牌缩放
  - HandCardsLayer._getStartPos / _getHandCardsStartPos / _adjustPosition
  - 操作按钮容器 _layoutButtons
坐标系:
  设计坐标: 原点左下角, y 向上, 设计分辨率 1280x720。
  画布像素: 原点左上角, y 向下(与截图一致)。窗口像素 = 画布像素 + 标题栏偏移(titlebar)。
-/
namespace MjLayout

def designW : Float := 1280.0
def designH : Float := 720.0

-- 来自源码的常量 (3D 牌面)
def cardW : Float := 91.0          -- Ue.Self_Hand_Card_Size.width
def cardH : Float := 132.0         -- Ue.Self_Hand_Card_Size.height
def cardSpace : Float := 90.0      -- Ue.Self_Hand_Card_Space
def takeOffset : Float := 32.0     -- Ue.Self_Card_To_Take_Card_Offset_2D.x
def fuziSpace : Float := 10.0      -- Ue.Self_Fuzi_Space_X (碰杠组之间)
def fuziToHand : Float := 26.0     -- Ue.Self_Fuzi_To_Hand_Offset_2D.x
def fuziOffsetY : Float := 1.0     -- Ue.Self_Fuzi_Offset_2D.y
def meldWidthGuess : Float := 0.0  -- 0 = 按源码规则自动计算每组宽度(见 meldWidth)
def btnPadX : Float := 170.0       -- 操作按钮区(3D) padding
def btnPadY : Float := 235.0
def btnGap : Float := 35.0
def handMaxCountDef : Nat := 14

/-- 按钮样式尺寸 (mj_preload_3d.plist sourceSize): 0红=胡/自摸 1黄=吃碰杠听 2绿=过 -/
def btnSize : Nat → Float × Float
  | 2 => (105, 116)
  | _ => (132, 144)

def btnStyle : String → Nat
  | "guo" => 2
  | "hu" => 0
  | "zimo" => 0
  | _ => 1  -- chi peng gang ting

/-- 从右到左的顺序: 过、吃、碰、杠、听、胡/自摸 -/
def btnOrder : List String := ["guo", "chi", "peng", "gang", "ting", "hu", "zimo"]

/-- HandLieCardsAtDown 相邻两张躺牌的 x 间距表(源码 p.resetPosition) -/
def lieSteps : Array Float := #[0, 57, 59, 60, 56, 58, 60, 59, 56, 59, 59, 58, 54, 57, 57, 56, 55, 57, 58]

/-- hand_down_lie_N.png 的原始宽度, N=1..17 -/
def lieW : Array Float := #[77, 78, 77, 72, 72, 70, 68, 63, 64, 63, 61, 60, 65, 66, 67, 69, 72]

/-- 第 j 组(0起)碰/杠牌组宽度(设计单位): 躺牌图序号从 3j+1 起, 宽 = steps[s]+steps[s+1]+第三张宽;
    杠的第4张叠在上面,不增加宽度。截图验证: 第1组=193, 第2组=184。 -/
def meldWidth (j : Nat) : Float :=
  let s := 3 * j + 1
  let third := min (s + 2) 17
  if s + 1 ≥ lieSteps.size then
    lieSteps[lieSteps.size - 1]! * 2.0 + lieW[16]!
  else
    lieSteps[s]! + lieSteps[s + 1]! + lieW[third - 1]!

/-- 画布与适配结果 -/
structure Canvas where
  w : Float           -- 画布像素(不含标题栏)
  h : Float
  factor : Float      -- 长边/短边
  k : Float           -- 设计 -> 像素 缩放
  dispW : Float       -- cc.winSize.width (设计单位)
  dispH : Float
  widescreen : Bool   -- factor > 1.85 -> FIXED_HEIGHT, 否则 FIXED_WIDTH
  deriving Repr

def Canvas.mk' (w h : Float) : Canvas :=
  let factor := max w h / min w h
  let wide := factor > 1.85
  let k := if wide then h / designH else w / designW
  { w, h, factor, k, dispW := w / k, dispH := h / k, widescreen := wide }

def Canvas.superHigh (c : Canvas) : Bool := c.factor < 1.21
def Canvas.super2to1 (c : Canvas) : Bool := c.factor > 2.09

/-- getScreenOffsetWidth: 宽屏为 56, 否则 0 -/
def Canvas.screenOffsetW (c : Canvas) : Float := if c.widescreen then 56 else 0

/-- HandCardKit.getHandCardScale (3D 分支) -/
def handScale (c : Canvas) (maxCount : Nat) (custom : Float := 1.0) : Float :=
  let mc := maxCount.toFloat
  if c.super2to1 then
    if maxCount ≤ 14 then custom * 1.0 else custom * 14.08 / mc
  else if c.superHigh then
    if maxCount ≤ 14 then custom * 0.93 else custom * 13.0 / mc
  else
    if maxCount ≤ 14 then custom * 0.98 else custom * 13.77 / mc

/-- 设计坐标(左下原点) -> 窗口像素(左上原点) -/
def toPx (c : Canvas) (dx dyUp titlebar : Float) : Float × Float :=
  (dx * c.k, c.h - dyUp * c.k + titlebar)

/-- 一张手牌的屏幕矩形(窗口像素) -/
structure Slot where
  index : Nat
  left : Float
  top : Float
  right : Float
  bottom : Float
  cx : Float
  cy : Float
  isLastSeparate : Bool  -- 可出牌时最后一张: 不参与排序, 单独放最右并 +32
  deriving Repr, Inhabited

/-- 一组碰/杠的屏幕位置 -/
structure Meld where
  index : Nat
  left : Float
  right : Float
  bottom : Float
  deriving Repr, Inhabited

structure HandLayout where
  canvas : Canvas
  scale : Float
  handStartDX : Float   -- 手牌起点 x(设计)
  overflow : Float      -- 超出右边界被整体左移的量(设计)
  canOut : Bool
  slots : Array Slot
  melds : Array Meld
  deriving Repr

/-- 手牌与碰杠组位置。handCount: 手牌张数(不含碰/杠牌组), handCount%3==2 即"可出牌";
    melds: 已有碰/杠组数; meldWidth: 每组宽度(设计), 0 表示自动; meldWidths 不为空时逐组使用 -/
def handLayoutOf (canvasW canvasH : Float) (handCount melds : Nat) (meldWidth' : Float)
    (maxCount : Nat) (titlebar : Float) (meldWidths : Array Float) : HandLayout := Id.run do
  let c := Canvas.mk' canvasW canvasH
  let s := handScale c maxCount 1.0
  let canOut := handCount % 3 == 2
  -- _getStartPos
  let x0 := max 2.0 (0.5 * (c.dispW - s * (maxCount.toFloat * cardW + takeOffset)))
  let y0 : Float := if c.widescreen then 16.0 else 6.0
  let widthOf := fun (j : Nat) =>
    if j < meldWidths.size then meldWidths[j]! else if meldWidth' > 0 then meldWidth' else meldWidth j
  let mut fuziX := x0
  let fuziY := y0 + fuziOffsetY
  let mut handX := x0
  if melds > 0 then
    let mut fw := 0.0
    for j in [0:melds] do
      fw := fw + widthOf j
    fw := fw + fuziSpace * (melds - 1).toFloat
    handX := fuziX + fw + fuziToHand  -- _getHandCardsStartPos
  -- 手牌本地 x (xs): 第 i 张 = i*90; 可出牌时最后 1 张 +32
  let mut xs : Array Float := #[]
  for i in [0:handCount] do
    xs := xs.push (i.toFloat * cardSpace)
  if canOut && handCount > 0 then
    xs := xs.set! (handCount - 1) (xs[handCount - 1]! + takeOffset)
  let right := if handCount > 0 then handX + s * (xs[handCount - 1]! + cardW) else handX
  -- _adjustPosition: 超出右边界整体左移
  let overflow := max 0 (right + 5 - (c.dispW - c.screenOffsetW))
  if overflow > 0 then
    handX := handX - overflow
    fuziX := max (fuziX - overflow) 0
  let wPx := s * cardW * c.k
  let hPx := s * cardH * c.k
  let mut slots : Array Slot := #[]
  for i in [0:handCount] do
    let (l, b) := toPx c (handX + s * xs[i]!) y0 titlebar
    slots := slots.push { index := i + 1, left := l, top := b - hPx, right := l + wPx, bottom := b,
                          cx := l + wPx / 2, cy := b - hPx / 2,
                          isLastSeparate := canOut && i == handCount - 1 }
  let mut ms : Array Meld := #[]
  let mut acc := 0.0
  for j in [0:melds] do
    let (l, b) := toPx c (fuziX + acc + fuziSpace * j.toFloat) fuziY titlebar
    ms := ms.push { index := j + 1, left := l, right := l + widthOf j * c.k, bottom := b }
    acc := acc + widthOf j
  return { canvas := c, scale := s, handStartDX := handX, overflow, canOut, slots, melds := ms }

/-- 一个操作按钮的节点中心与矩形(窗口像素); w h 为设计单位 -/
structure Button where
  name : String
  w : Float
  h : Float
  cx : Float
  cy : Float
  left : Float
  right : Float
  top : Float
  bottom : Float
  deriving Repr, Inhabited

/-- 按钮位置, actions 例如 ["guo","peng"]; 从右到左按 btnOrder 排。
    精灵图的可见圆心比节点中心偏左上约 (-8,+14) 设计像素。 -/
def buttonLayoutOf (canvasW canvasH : Float) (actions : List String) (titlebar : Float) : Array Button := Id.run do
  let c := Canvas.mk' canvasW canvasH
  let mut aOff := -btnPadX
  let mut out : Array Button := #[]
  for name in btnOrder do
    if actions.contains name then
      let (w, h) := btnSize (btnStyle name)
      let cxD := c.dispW - c.screenOffsetW + aOff - w / 2
      out := out.push { name, w, h, cx := cxD * c.k, cy := c.h - btnPadY * c.k + titlebar,
                        left := (cxD - w / 2) * c.k, right := (cxD + w / 2) * c.k,
                        top := c.h - (btnPadY + h / 2) * c.k + titlebar,
                        bottom := c.h - (btnPadY - h / 2) * c.k + titlebar }
      aOff := aOff - (w + btnGap)
  return out

end MjLayout
