// fiddler_dds, PC1: every 200 ms (5 Hz) Fiddler seals one segment, Captures\fdds\<capture>\segNNNNNN.saz,
// and clears nothing, so a WebSocket is never cut.  A segment holds
//   - every session new since the last segment, or whose state changed (an in-flight one as it
//     stands; the bridge writes a session to DDS only once it is finished)
//   - every WebSocket that moved since the last segment, with all its messages so far
// A tick with nothing new writes nothing.  Each segment is written to a .tmp name and renamed, so
// send_segments.ps1 never picks up half a file.  What it saves is what tools/fiddler_5hz.py plays
// in tests/seg5hz.sh.
//
// Rules > Customize Rules (CustomRules.js):
//   1. inside "class Handlers", paste everything below the line;
//   2. in the OnBoot() that CustomRules.js already has, add one line:   FddsStart();
//      (no OnBoot? paste:  static function OnBoot() { FddsStart(); } )
//      and the first line of OnPeekAtResponseHeaders and of OnBeforeResponse:  FddsNote(oSession);
//   3. save, then restart Fiddler (OnBoot runs only when Fiddler starts, so saving the rules again
//      mid-run does not start a second timer).  The Log tab says "fdds: sealing ... at 5 Hz".
// fiddler/CustomRules.js is the stock rules file with all of this already in it.
// Members of Fiddler this uses that I could not run here: Utilities.WriteSessionArchive,
// Session.bHasWebSocketMessages, Session.__oTunnel (IngressByteCount / EgressByteCount).  If the
// Log tab shows "fdds: tick failed", send me that line.
// ------------------------------------------------------------------------------------------------
    static var fddsDir: String = null;
    static var fddsSeg: int = 0;
    static var fddsSaved: System.Collections.Hashtable = new System.Collections.Hashtable();  // id -> what it was when saved
    static var fddsTimer: System.Timers.Timer = null;
    static var fddsErrors: int = 0;
    // a game socket that closed is said once in fdds.log, and none open for 30 s after it is warned of:
    // 12/29 12:09:47 PC1's network came back, socket 1007 closed and the hand went on on a host the
    // filter did not keep; nothing in fdds.log said so, the session had to be exported to see it
    static var fddsClosedNoted: System.Collections.Hashtable = new System.Collections.Hashtable();
    static var fddsSeenOpen: System.Collections.Hashtable = new System.Collections.Hashtable();   // id -> its tunnel was seen open
    static var fddsAllClosedTicks: long = 0;
    static var fddsNoneOpenWarned: Boolean = false;
    // only what is sealed: the game's WebSocket (dif2009.jiaxiangxm.com in 1215_majiang.saz: 11.6 kB of
    // frames for the whole hand, of the 6.8 MB the capture holds — the rest is the hall's pages and assets)
    // and the game reconnects to its other domain: 12/29 12:09:47 PC1's network came back, socket 1007 on
    // dif2009.jiaxiangxm.com closed and the hand went on as 1105 on dif2009.jiaxianggame.com, not sealed
    static var fddsKeep: System.Text.RegularExpressions.Regex =
        new System.Text.RegularExpressions.Regex("^dif\\d*\\.jiaxiang(xm|game)\\.com$", System.Text.RegularExpressions.RegexOptions.IgnoreCase);

    // the game's sockets, noted from the proxy's threads as their handshake's headers come
    static var fddsLive: System.Collections.ArrayList = new System.Collections.ArrayList();
    static var fddsNoted: System.Collections.Hashtable = new System.Collections.Hashtable();
    static function FddsNote(s: Session) {
        if (!FddsKept(s)) return;
        System.Threading.Monitor.Enter(fddsLive);
        try {
            if (fddsNoted[s.id] == null) { fddsNoted[s.id] = true; fddsLive.Add(s); FddsLog("fdds: game socket " + s.id + " " + s.hostname); }
        } finally {
            System.Threading.Monitor.Exit(fddsLive);
        }
    }

    static function FddsKept(s: Session): Boolean {
        return s.responseCode == 101 && !s.HTTPMethodIs("CONNECT") && fddsKeep.IsMatch(s.hostname);
    }

    // to Fiddler's Log tab and to <capture>\fdds.log (readable without the GUI)
    static function FddsLog(t: String) {
        FiddlerApplication.Log.LogString(t);
        try {
            System.IO.File.AppendAllText(System.IO.Path.Combine(fddsDir, "fdds.log"), DateTime.Now.ToString("HH:mm:ss.fff ") + t + "\r\n");
        } catch (e) { }
    }

    static function FddsStart() {
        var cap: String = "fiddler-" + DateTime.Now.ToString("yyyyMMdd-HHmmss");
        fddsDir = System.IO.Path.Combine(CONFIG.GetPath("Captures"), "fdds\\" + cap);
        System.IO.Directory.CreateDirectory(fddsDir);
        fddsTimer = new System.Timers.Timer(200);
        fddsTimer.AutoReset = false;                 // the next tick is armed when this one is done
        fddsTimer.add_Elapsed(FddsTick);
        fddsTimer.Start();
        FddsLog("fdds: sealing " + fddsDir + "\\segNNNNNN.saz at 5 Hz");
    }

    static function FddsMark(s: Session): String {
        var m: String = s.state.ToString();
        if (s.bHasWebSocketMessages) {
            try {
                var t = s.__oTunnel;
                m += "|" + (t == null ? "closed" : (t.IngressByteCount + t.EgressByteCount).ToString());
            } catch (e) {
                m += "|" + DateTime.Now.Ticks;      // cannot tell whether it moved: take it every tick
            }
        }
        return m;
    }

    // FddsWatchClose: each game socket noted that is now done is said once ("closed"); when none is
    // open for 30 s after one closed, that is said once too, until one is open again.
    static function FddsWatchClose(all: Session[]) {
        var open: int = 0;
        for (var i: int = 0; i < all.Length; i++) {
            var s: Session = all[i];
            if (!FddsKept(s)) continue;
            // closed: its tunnel seen open, now gone or not open — not ServerDoneResponse, which Fiddler sets
            // at the handshake's 101 too (12/29 14:40:30 socket 454 said closed 92 ms after it opened)
            var t = s.__oTunnel;
            var isOpen: Boolean = (t != null) && t.IsOpen;
            if (isOpen) { fddsSeenOpen[s.id] = true; }
            if (!isOpen && fddsSeenOpen[s.id] != null) {
                if (fddsClosedNoted[s.id] == null) {
                    fddsClosedNoted[s.id] = true;
                    FddsLog("fdds: game socket " + s.id + " " + s.hostname + " closed");
                }
            } else {
                open++;   // open, or not yet seen open (its tunnel still being made)
            }
        }
        if (open > 0) { fddsAllClosedTicks = 0; fddsNoneOpenWarned = false; return; }
        if (fddsClosedNoted.Count == 0) return;
        var now: long = DateTime.Now.Ticks;
        if (fddsAllClosedTicks == 0) { fddsAllClosedTicks = now; return; }
        if (!fddsNoneOpenWarned && now - fddsAllClosedTicks >= 30 * TimeSpan.TicksPerSecond) {
            fddsNoneOpenWarned = true;
            FddsLog("fdds: no game socket open for 30 s since one closed: a reconnect not sealed? its host not kept by fddsKeep, or not through Fiddler");
        }
    }

    static function FddsTick(sender: Object, e: System.Timers.ElapsedEventArgs) {
        try {
            // the game's sockets noted as their handshake came (FddsNote), not the session list: GetAllSessions()
            // reads the UI's ListView, which this timer's thread-pool thread is not; 12/17 23:51 on PC1 every
            // tick failed "InvalidArgument='128' ... 'index'" while the list changed under it, and nothing was sealed
            var all: Session[];
            System.Threading.Monitor.Enter(fddsLive);
            try {
                all = new Session[fddsLive.Count];
                for (var a: int = 0; a < fddsLive.Count; a++) all[a] = Session(fddsLive[a]);
            } finally {
                System.Threading.Monitor.Exit(fddsLive);
            }
            try { FddsWatchClose(all); } catch (wx) { if (fddsErrors++ < 20) FddsLog("fdds: watching the sockets failed: " + wx); }   // the sealing goes on
            var pick = new System.Collections.ArrayList();
            var marks = new System.Collections.ArrayList();
            for (var i: int = 0; i < all.Length; i++) {
                if (!FddsKept(all[i])) continue;
                var m: String = FddsMark(all[i]);
                if (fddsSaved[all[i].id] != m) { pick.Add(all[i]); marks.Add(m); }
            }
            if (pick.Count > 0) {
                var arr: Session[] = new Session[pick.Count];
                for (var j: int = 0; j < pick.Count; j++) arr[j] = Session(pick[j]);
                var name: String = System.IO.Path.Combine(fddsDir, "seg" + (fddsSeg + 1).ToString("000000") + ".saz");
                if (Utilities.WriteSessionArchive(name + ".tmp", arr, null, false)) {
                    System.IO.File.Move(name + ".tmp", name);
                    fddsSeg++;
                    for (var k: int = 0; k < arr.Length; k++) fddsSaved[arr[k].id] = marks[k];
                    if (fddsSeg % 300 == 0) FddsLog("fdds: " + fddsSeg + " segments sealed");
                }
            }
        } catch (ex) {
            if (fddsErrors++ < 20) FddsLog("fdds: tick failed: " + ex);   // nothing marked: the next tick takes it again
        } finally {
            fddsTimer.Start();
        }
    }
