"""Local session history, opt-in sharing and moderated memories for individual LAN saves."""
import json
import re
import secrets
import shutil
import time
import unicodedata

from access import OWNER
from account_links import roots
import fabric
import story_photos
import story_sessions

PAGE_SIZE = 20
MAX_ITEMS = 300
MAX_PENDING = 8
MAX_STORAGE = 512 * 1024**2
ID = re.compile("[0-9a-f]{32}")
# Only fixed labels, never raw mod-supplied strings, appear in the guest view.
PUBLIC_TITLES = frozenset((
    "Stone Age", "Getting an Upgrade", "Acquire Hardware", "Suit Up", "Hot Stuff",
    "Isn't It Iron Pick", "Not Today, Thank You", "Ice Bucket Challenge", "Diamonds!",
    "We Need to Go Deeper", "Cover Me with Diamonds", "Enchanter", "Eye Spy", "The End?",
    "The End", "Free the End", "The Next Generation", "Remote Getaway", "The City at the End of the Game",
    "Sky's the Limit", "Adventure", "Monster Hunter", "Sweet Dreams", "Adventuring Time",
    "A Seedy Place", "Best Friends Forever", "Two by Two", "Fishy Business", "Husbandry",
    "A Terrible Fortress", "Return to Sender", "Into Fire", "Local Brewery", "Withering Heights",
    "Bring Home the Beacon", "A Furious Cocktail", "How Did We Get Here?", "A Balanced Diet",
))


def install(db):
    db.execute("CREATE TABLE IF NOT EXISTS story_shares(world TEXT PRIMARY KEY)")
    db.execute("""CREATE TABLE IF NOT EXISTS story_memories(
        id TEXT PRIMARY KEY, world TEXT NOT NULL, at INTEGER NOT NULL,
        member TEXT NOT NULL, author TEXT NOT NULL, caption TEXT NOT NULL,
        visibility TEXT NOT NULL CHECK(visibility IN ('private','pending','shared')),
        size INTEGER NOT NULL, photo BLOB, reviewed INTEGER NOT NULL DEFAULT 0)""")
    db.execute("CREATE INDEX IF NOT EXISTS story_order ON story_memories(world,at DESC,id DESC)")
    db.execute("CREATE INDEX IF NOT EXISTS story_review ON story_memories(world,visibility,member)")
    # A grant is checked again on every read, including photo reads. Removing the
    # last one also closes the story so a later re-grant requires fresh consent.
    db.execute("""CREATE TRIGGER IF NOT EXISTS story_withdraw AFTER DELETE ON door_grants BEGIN
        DELETE FROM story_memories WHERE world=OLD.world AND member=OLD.member AND visibility='pending';
        DELETE FROM story_shares WHERE world=OLD.world
           AND NOT EXISTS (SELECT 1 FROM door_grants WHERE world=OLD.world);
    END""")
    # Open Door advances one shared world. Manual Resume starts a different story.
    db.execute("""CREATE VIEW IF NOT EXISTS story_runs AS
        SELECT coalesce(d.world,r.id) AS world, s.id, s.started, s.ended, s.seconds,
               s.partial,s.players,s.peak,s.milestones,r.status,r.backup
          FROM story_sessions s JOIN requests r ON r.id=s.id
          LEFT JOIN door_sessions d ON d.id=r.id
         WHERE r.game='minecraft' AND r.actor='Host' AND r._trial=0 AND r._friend_game='' AND s.started>0""")


def _worlds(db, owner, member):
    rows = db.execute("""SELECT r.id, r.created, r.modpack, r.mod_revision, r._base_version, r._profile,
                  r._mode, l.name, s.world IS NOT NULL AS shared, a.recent,
                  (SELECT count(*) FROM story_memories m
                    WHERE m.world=r.id AND m.visibility='pending') AS pending
             FROM requests r
             LEFT JOIN door_labels l ON l.world=r.id
             LEFT JOIN story_shares s ON s.world=r.id
             LEFT JOIN (SELECT world,max(started) AS recent FROM story_runs GROUP BY world) a ON a.world=r.id
            WHERE r.actor=? AND r.game='minecraft' AND r._trial=0 AND r._friend_game=''
              AND NOT EXISTS (SELECT 1 FROM door_sessions d WHERE d.id=r.id)
              AND (a.recent IS NOT NULL OR (r.backup=1 AND r.status='stopped'))
              AND (? OR (s.world IS NOT NULL AND EXISTS
                   (SELECT 1 FROM door_grants g WHERE g.member=? AND g.world=r.id)))
            ORDER BY coalesce(a.recent,r.created) DESC,r.id""", (OWNER, owner, member))
    result = {}
    for row in rows:
        ident = row["id"]
        if not ID.fullmatch(ident):
            continue
        title = {"new":"Survival","creative":"Creative","flat":"Flat"}.get(row["_mode"],"World")
        if row["modpack"] == "catalog":
            try:
                version = json.loads(row["_profile"])["version"]
                if not isinstance(version, str):
                    version = ""
            except (KeyError, ValueError, TypeError, RecursionError):
                version = ""
        elif row["modpack"] == "fabric26":
            version = fabric.VERSION
        else:
            version = row["mod_revision"] or row["_base_version"]
        when = time.strftime("%b %d, %Y", time.localtime(row["created"]))
        world = dict(id=ident, name=row["name"] or f"{title} · {when} · {ident[:6]}",
                     version=version, shared=bool(row["shared"]))
        if owner:
            world["pending"] = row["pending"]
        result[ident] = world
    return result


def _previous(db, world, worlds):
    row = db.execute("""SELECT coalesce(d.world,substr(r.world,6)) AS parent
                         FROM requests r LEFT JOIN door_sessions d ON d.id=substr(r.world,6)
                        WHERE r.id=? AND r.world LIKE 'copy:%'""", (world,)).fetchone()
    if row and row["parent"] != world and row["parent"] in worlds:
        return dict(id=row["parent"],name=worlds[row["parent"]]["name"])


def _stats(db, world):
    row = db.execute("""SELECT count(*) AS sessions,coalesce(sum(CASE WHEN ended>0 THEN seconds ELSE 0 END),0)
                       AS seconds,coalesce(max(peak),0) AS peak,coalesce(sum(milestones),0) AS milestones,
                       coalesce(max(partial),0) AS partial FROM story_runs WHERE world=?""", (world,)).fetchone()
    return dict(row, partial=bool(row["partial"]))


def _session(db, world, ident, owner):
    r = db.execute("SELECT * FROM story_runs WHERE id=?", (ident,)).fetchone()
    live = not r["ended"] and r["status"] in ("running", "stopping")
    details = story_sessions.detail(db, ident)
    item = dict(kind="session",id=ident,at=r["started"],ended=r["ended"],seconds=r["seconds"],
                live=live,partial=details["partial"] or not r["ended"],players=r["players"],peak=r["peak"],
                milestoneCount=r["milestones"],saved=bool(r["backup"]),version=world["version"])
    if owner:
        item.update(names=details["players"], milestones=details["milestones"])
    else:
        item["milestones"] = [dict(title=a["title"]) for a in details["milestones"]
                              if a["title"] in PUBLIC_TITLES or a["title"] in story_sessions.VANILLA_TITLES]
    return item


def _memory(db, ident, member):
    r = db.execute("""SELECT id,at,member,author,caption,visibility,size FROM story_memories
                       WHERE id=?""", (ident,)).fetchone()
    return dict(kind="memory",id=ident,at=r["at"],author=r["author"],caption=r["caption"],
                mine=member==r["member"],visibility=r["visibility"],
                photo="/api/story/photo/"+ident if r["size"] else "")


def _page(db, world, member, owner, before, pending):
    # Cursor refers to a visible entry, so new posts do not shift page boundaries.
    sql = """WITH items AS (
        SELECT started AS at,id,0 AS position,'session' AS kind FROM story_runs WHERE world=:w AND NOT :pending
        UNION ALL
        SELECT at,id,rowid AS position,'memory' AS kind FROM story_memories WHERE world=:w
          AND (NOT :pending OR visibility='pending')
          AND (:owner OR visibility='shared' OR (member=:member AND visibility='pending'))
    ) """
    args = dict(w=world["id"], owner=owner, member=member, pending=pending, limit=PAGE_SIZE+1)
    where = ""
    if before is not None:
        # 52 bits fit in a browser number. Resolve against this exact filtered feed.
        if type(before) is not int or not 1 <= before <= 2**52:
            raise ValueError("Refresh World Story and try again.")
        args["cursor"] = f"{before-1:013x}"
        match = db.execute(sql + "SELECT at,id,position FROM items WHERE substr(id,1,13)=:cursor LIMIT 2",args).fetchall()
        if len(match) != 1:
            raise ValueError("The story changed. Refresh to see the latest entries.")
        args.update(at=match[0]["at"],ident=match[0]["id"],position=match[0]["position"])
        where = "WHERE (at,position,id)<(:at,:position,:ident)"
    rows = db.execute(sql + f"SELECT * FROM items {where} ORDER BY at DESC,position DESC,id DESC LIMIT :limit",args).fetchall()
    next_page = int(rows[PAGE_SIZE-1]["id"][:13],16)+1 if len(rows)>PAGE_SIZE else None
    entries = [_session(db, world, row["id"], owner) if row["kind"] == "session"
               else _memory(db,row["id"],member) for row in rows[:PAGE_SIZE]]
    return entries, next_page


def _fields(body, *expected):
    if set(body) != {"action","world",*expected}:
        raise ValueError("Check the selected world and try again.")
    for field in expected:
        if field in ("allow","share","pending","preview") and type(body[field]) is not bool:
            raise ValueError("Choose a sharing option.")
    if "id" in expected and (not isinstance(body["id"],str) or not ID.fullmatch(body["id"])):
        raise ValueError("Select a memory.")


def _caption(text):
    if not isinstance(text, str):
        raise ValueError("Enter a short note.")
    text = text.replace("\r\n","\n").strip()
    text = "".join(" " if unicodedata.category(c)=="Zs" else c for c in text)
    if len(text)>400 or any(c not in "\n\u200c\u200d" and not c.isprintable() for c in text):
        raise ValueError("Use up to 400 characters and plain line breaks.")
    return text


class WorldStory:
    def __init__(self, app):
        self.app = app
        self.h = app.harbor
        self.access = app.access
        with self.h._db() as db:
            install(db)

    def _identity(self, actor, scope, key):
        if scope == "local" and actor == OWNER:
            return True, "host"
        if scope == "guest":
            d = self.app.accounts._guest(key)
            if d and actor == d["actor"]:
                # Guests without a saved trusted profile get only an empty welcome screen.
                return False, d["id"] if d.get("profile",{}).get("trusted") else ""
        raise PermissionError

    def can_upload(self, actor, key):
        with self.access.lock:
            _, member = self._identity(actor, "guest", key)
            if not member:
                return False
            with self.h._db() as db:
                return bool(db.execute("""SELECT 1 FROM door_grants JOIN story_shares USING(world)
                                          WHERE member=? LIMIT 1""", (member,)).fetchone())

    def _audience(self, db, world):
        allowed = {r[0] for r in db.execute("SELECT member FROM door_grants WHERE world=?",(world,))}
        return sorted((d["actor"] for _,d in roots(self.access)
                       if d["id"] in allowed and d.get("profile",{}).get("trusted")),key=str.casefold)

    def _add(self, db, world, member, actor, body, image):
        owner = member=="host"
        caption = _caption(body["caption"])
        if not (caption or image):
            raise ValueError("Write a note or choose a screenshot.")
        if body["share"] and not world["shared"]:
            raise ValueError("Turn on sharing for this story first.")
        if not owner:
            if not body["share"]:
                raise PermissionError
            waiting = db.execute("""SELECT count(*) FROM story_memories
                                    WHERE member=? AND world=? AND visibility='pending' AND reviewed=0""",(member,world['id'])).fetchone()[0]
            if waiting >= MAX_PENDING:
                raise ValueError("Wait for the host to review your other memories first.")
        size = len(image) if image else 0
        if db.execute("SELECT count(*) FROM story_memories WHERE world=?",(world["id"],)).fetchone()[0] >= MAX_ITEMS:
            raise ValueError("This story is full. Remove a memory before adding another one.")
        if size:
            used = db.execute("SELECT coalesce(sum(size),0) FROM story_memories").fetchone()[0]
            if used+size>MAX_STORAGE or shutil.disk_usage(self.h.root).free < 4*1024**3 + size*3:
                raise ValueError("There’s no room for more photos. Free space or save a note instead.")
        visibility = ("shared" if body["share"] else "private") if owner else "pending"
        db.execute("""INSERT INTO story_memories(id,world,at,member,author,caption,visibility,size,photo)
                      VALUES (?,?,?,?,?,?,?,?,?)""",
                   (secrets.token_hex(16),world["id"],int(time.time()),member,actor,caption,visibility,size,image))

    def _edit(self, db, world, owner, member, body):
        action = body["action"]
        if action=="sharing" and owner:
            _fields(body,"allow")
            if body["allow"]:
                if not self._audience(db,world["id"]):
                    raise ValueError("Choose a trusted player in Open Door first.")
                db.execute("INSERT OR IGNORE INTO story_shares VALUES (?)",(world["id"],))
            else:
                db.execute("DELETE FROM story_shares WHERE world=?",(world["id"],))
            return
        if action not in ("publish","remove"):
            raise PermissionError
        _fields(body,"id",*(["allow"] if action=="publish" else []))
        row = db.execute("SELECT member,visibility FROM story_memories WHERE world=? AND id=?",
                         (world["id"],body["id"])).fetchone()
        if not row or (not owner and (row["member"]!=member or action!="remove")):
            raise PermissionError
        if action=="remove":
            db.execute("DELETE FROM story_memories WHERE id=?",(body["id"],))
        else:
            if body["allow"] and not world["shared"]:
                raise ValueError("Turn on sharing for this story first.")
            visibility = "shared" if body["allow"] else "private" if row["member"]=="host" else "pending"
            db.execute("UPDATE story_memories SET visibility=?,reviewed=1 WHERE id=?",(visibility,body["id"]))

    def handle(self, actor, scope, key, body):
        body = {} if body is None else body
        if not isinstance(body,dict):
            raise ValueError("Choose a story action.")
        action = body.get("action")
        world_id = body.get("world")
        if body and (not isinstance(world_id,str) or not ID.fullmatch(world_id) or not isinstance(action,str)):
            raise ValueError("Choose a world.")
        image = None
        if action=="add":
            _fields(body,"photo","caption","share")
            if not isinstance(body["photo"],str):
                raise ValueError("Choose a valid screenshot.")
            if body["photo"]:
                with self.access.lock, self.h._db() as db:
                    owner, member = self._identity(actor, scope, key)
                    if not member or world_id not in _worlds(db,owner,member):
                        raise PermissionError
                image = story_photos.clean(body["photo"])
        with self.access.lock, self.h._db() as db:
            # Check again after image processing in case access changed in between.
            owner, member = self._identity(actor,scope,key)
            worlds = _worlds(db,owner,member) if member else {}
            if body and world_id not in worlds:
                raise PermissionError
            if action=="view":
                _fields(body,*(k for k in ("preview","pending","before") if k in body))
            elif action=="add":
                self._add(db,worlds[world_id],member,actor,body,image)
            elif body:
                self._edit(db,worlds[world_id],owner,member,body)
            if body and action!="view":
                worlds = _worlds(db,owner,member)
            preview, pending = body.get("preview",False), body.get("pending",False)
            if (preview or pending) and (not owner or preview and pending):
                raise PermissionError
            selected = world_id or next(iter(worlds),"")
            if preview:
                owner, member = False, ""
                worlds = {selected:{k:v for k,v in worlds[selected].items() if k!="pending"}}
            result = dict(owner=owner,me="" if preview else actor,worlds=list(worlds.values()),
                          selected=selected,preview=preview,story=None)
            if selected:
                world = worlds[selected]
                entries, more = _page(db,world,member,owner,body.get("before"),pending)
                story = dict(entries=entries,stats=_stats(db,selected),shared=world["shared"],next=more)
                if owner:
                    story.update(access=self._audience(db,selected),pending=world["pending"],
                                 previous=_previous(db,selected,worlds))
                result["story"] = story
            return result

    def photo(self, actor, scope, key, ident):
        with self.access.lock, self.h._db() as db:
            owner, member = self._identity(actor,scope,key)
            row = db.execute("SELECT world,visibility,member,size FROM story_memories WHERE id=?",(ident,)).fetchone()
            if (not member or not row or not 0 < row["size"] <= story_photos.MAX_BYTES
                    or row["world"] not in _worlds(db,owner,member)
                    or not (owner or row["visibility"]=="shared" or
                            row["visibility"]=="pending" and row["member"]==member)):
                raise PermissionError
            return db.execute("SELECT photo FROM story_memories WHERE id=?",(ident,)).fetchone()[0]
