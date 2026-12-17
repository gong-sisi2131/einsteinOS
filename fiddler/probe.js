// fiddler_dds probe: prints, in Fiddler's Log tab, what this Fiddler's Session and WebSocketMessage
// really have, so the sender is written against members that exist.  Changes no traffic.
//
// Rules > Customize Rules (CustomRules.js):
//   1. at the top, next to the other import lines:   import System.Reflection;
//   2. inside "class Handlers", paste everything below the line.  If CustomRules.js already has an
//      OnWebSocketMessage or OnDone, put this body at the top of that function instead.
//   3. save; Fiddler recompiles it.  Let some WebSocket traffic through (open the game), then copy
//      the lines starting with FDDS from the Log tab.
// ------------------------------------------------------------------------------------------------
    static var fddsProbeWs: int = 0;
    static var fddsProbeS: int = 0;

    static function FddsDump(o: Object, label: String, filter: String) {
        var t: Type = o.GetType();
        var bf = BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance;
        var ms: MemberInfo[] = t.GetMembers(bf);
        FiddlerApplication.Log.LogString("FDDS " + label + " type " + t.FullName + ", " + ms.Length + " members");
        for (var i: int = 0; i < ms.Length; i++) {
            var s: String = ms[i].MemberType + " " + ms[i].ToString();
            if (filter == null || s.IndexOf(filter) >= 0) FiddlerApplication.Log.LogString("FDDS " + label + " | " + s);
        }
    }

    static function OnWebSocketMessage(oMsg: WebSocketMessage) {
        if (fddsProbeWs++ > 0) return;
        try {
            FddsDump(oMsg, "WebSocketMessage", null);
            var bf = BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance;
            var fs: FieldInfo[] = oMsg.GetType().GetFields(bf);
            for (var i: int = 0; i < fs.Length; i++) {
                var v = fs[i].GetValue(oMsg);
                var tn: String = (v == null) ? "null" : v.GetType().FullName;
                FiddlerApplication.Log.LogString("FDDS field " + fs[i].Name + " = " + tn);
                if (v != null && tn.IndexOf("WebSocket") >= 0 && tn != "Fiddler.WebSocketMessage" && tn != "Fiddler.WebSocketTimers")
                    FddsDump(v, "owner", null);
            }
            var raw: byte[] = oMsg.ToByteArray();
            FiddlerApplication.Log.LogString("FDDS ToByteArray " + raw.Length + " bytes, first " +
                BitConverter.ToString(raw, 0, System.Math.Min(16, raw.Length)));
            FiddlerApplication.Log.LogString("FDDS ID " + oMsg.ID + " DoneRead " + oMsg.Timers.dtDoneRead.ToString("o") +
                " | ToString: " + oMsg.ToString());
        } catch (e) {
            FiddlerApplication.Log.LogString("FDDS ws probe error: " + e);
        }
    }

    static function OnDone(oSession: Session) {
        if (fddsProbeS++ > 0) return;
        try {
            FddsDump(oSession, "Session", "Write");
            FiddlerApplication.Log.LogString("FDDS session id " + oSession.id + " " + oSession.fullUrl);
        } catch (e) {
            FiddlerApplication.Log.LogString("FDDS session probe error: " + e);
        }
    }
