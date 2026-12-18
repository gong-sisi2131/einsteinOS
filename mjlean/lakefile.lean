import Lake
open Lake DSL

-- mjlean: the Nanning mahjong (微乐) self-hand geometry of majiang_artifacts' mj_layout (Python and
-- Go), and the client's hand order, in Lean 4 — geometry only, no input sent anywhere.
package mjlean

lean_lib MjLayout

@[default_target]
lean_exe mj_layout where
  root := `Main

lean_exe mjpos where
  root := `Pos

lean_exe mjtest where
  root := `Test

lean_exe mjgolden where
  root := `Golden
