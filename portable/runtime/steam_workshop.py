"""Read public Steam metadata to draft Project Zomboid Build 42 server settings."""
import html
import http.client
import json
import re
import time
from urllib.parse import parse_qs, urlencode, urlsplit

import dedicated_games

SITE = "https://steamcommunity.com/sharedfiles/filedetails/?id="
ID = re.compile(r"[1-9][0-9]{0,18}")
TAG = re.compile(r"\[/?(?:b|i|u|h[1-6]|code|list|quote|spoiler|table|tr|td|th)(?:=[^]\r\n]*)?\]",re.I)
LABEL = re.compile(r"^\s*(mod\s*id|map\s*folder)\s*[:：]\s*(.{1,130}?)\s*$",re.I)
BUSY = "Steam could not return Workshop details. Try again later or add the entry manually."


def _id(value):
    error = "Paste a Steam Workshop item or collection link, or its numeric ID."
    if not isinstance(value,str) or not 1 <= len(value) <= 1000 or not value.isprintable():
        raise ValueError(error)
    value = value.strip()
    if ID.fullmatch(value):
        return value
    target = urlsplit(value)
    if (target.scheme != "https" or target.netloc.lower() != "steamcommunity.com" or
            target.path.rstrip("/") not in ("/sharedfiles/filedetails","/workshop/filedetails")):
        raise ValueError(error)
    ids = parse_qs(target.query,keep_blank_values=True,max_num_fields=25).get("id",[])
    if len(ids) != 1 or not ID.fullmatch(ids[0]):
        raise ValueError(error)
    return ids[0]


def _post(method, ids):
    """Use only numeric IDs on the official fixed endpoint, never fetch the pasted URL."""
    if (method not in ("GetCollectionDetails","GetPublishedFileDetails") or not 1 <= len(ids) <= 100
            or not all(ID.fullmatch(v) for v in ids)):
        raise ValueError(BUSY)
    fields = {"collectioncount" if method=="GetCollectionDetails" else "itemcount":len(ids)}
    fields.update({f"publishedfileids[{i}]":v for i,v in enumerate(ids)})
    conn = http.client.HTTPSConnection("api.steampowered.com",timeout=8)
    try:
        stop = time.monotonic()+15
        conn.request("POST",f"/ISteamRemoteStorage/{method}/v1/",urlencode(fields),
                     {"Content-Type":"application/x-www-form-urlencoded","User-Agent":"GameHarbor/0.1"})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError(BUSY)
        data = bytearray()
        while chunk := response.read(65536):
            data.extend(chunk)
            if len(data) > 12*1024**2 or time.monotonic() > stop:
                raise ValueError(BUSY)
        result = json.loads(data)["response"]
        if result["result"] != 1:
            raise ValueError(BUSY)
        return result
    except (KeyError,TypeError,ValueError,RecursionError,OSError,http.client.HTTPException):
        raise ValueError(BUSY) from None
    finally:
        conn.close()


def _entry(key, row):
    if (row.get("result") != 1 or row.get("consumer_app_id") != 108600
            or row.get("banned") or row.get("visibility") != 0):
        return None
    ids, maps, warnings = [],[],[]
    description = html.unescape(str(row.get("description",""))[:64000])
    for line in description.splitlines():
        if len(line)>400:
            continue
        m = LABEL.fullmatch(TAG.sub("",line))
        if not m:
            continue
        mod = m[1].lower().startswith("mod")
        value = m[2].strip().removeprefix("\\") if mod else m[2].strip()
        try:
            dedicated_games.validate(dict(game="zomboid",mods=[dict(workshop=key,
                id=value if mod else "map",map="" if mod else value)]))
        except ValueError:
            continue
        target = ids if mod else maps
        if value not in target and len(target) < 24:
            target.append(value)
    if not ids:
        warnings.append("Steam did not list a usable Mod ID. Check the author’s page or mod.info.")
    elif len(ids)>1:
        warnings.append("This item lists several Mod IDs. Select only the ones needed for Build 42.")
    if len(maps)>1:
        warnings.append("Review map folders and their order against the author’s instructions.")
    if re.search(r"\b(?:requires?|required|dependencies|dependency|load order)\b",description,re.I):
        warnings.append("Check required items and load order on the Workshop page.")
    title = "".join(c for c in str(row.get("title","")) if c.isprintable())[:150]
    tags = row.get("tags") or []
    metadata = " ".join(str(x.get("tag", "")) for x in tags if isinstance(x, dict))
    builds = set(re.findall(r"(?i)\b(?:b(?:uild)?[\s.:_-]*)?(4[12])(?:\.\d+)*\b", title + " " + metadata))
    if builds == {"41"}:
        warnings.insert(0, "Only Build 41 is advertised. Look for a Build 42 release before adding this mod.")
    elif builds == {"41", "42"}:
        warnings.insert(0, "Both builds are advertised. Choose the Build 42 Mod ID.")
    elif not builds:
        warnings.append("Build compatibility is unconfirmed. Verify Build 42 with the author.")
    return dict(workshop=key,title=title or "Item "+key,url=SITE+key,ids=ids,maps=maps,warnings=warnings)


def handle(body):
    if not isinstance(body,dict) or set(body)!={"input"}:
        raise ValueError("Choose a Steam Workshop link.")
    key = _id(body["input"])
    choices = _post("GetCollectionDetails",[key]).get("collectiondetails")
    if (not isinstance(choices,list) or len(choices)!=1 or not isinstance(choices[0],dict)
            or choices[0].get("publishedfileid")!=key):
        raise ValueError(BUSY)
    parent = choices[0]
    warnings = ["Steam descriptions can omit requirements. Check Build 42 support, dependencies and load order."]
    if parent.get("result")==1:
        children = parent.get("children")
        if not isinstance(children,list) or not children:
            raise ValueError("This collection has no accessible items.")
        if len(children)>100:
            raise ValueError("Choose a smaller collection or add individual links. Harbor supports 100 entries.")
        ids = []
        for child in children:
            if (not isinstance(child,dict) or child.get("filetype")!=0 or
                    not isinstance(child.get("publishedfileid"),str) or not ID.fullmatch(child["publishedfileid"])):
                raise ValueError("Nested collections need separate links. Add each collection individually.")
            if child["publishedfileid"] not in ids:
                ids.append(child["publishedfileid"])
    elif parent.get("result")==9:
        ids = [key]
    else:
        raise ValueError("Steam could not identify this item. Check that it’s public.")
    details = _post("GetPublishedFileDetails",ids).get("publishedfiledetails")
    if not isinstance(details,list):
        raise ValueError(BUSY)
    entries = {row["publishedfileid"]:row for row in details
               if isinstance(row,dict) and row.get("publishedfileid") in ids}
    items = []
    for value in ids:
        entry = _entry(value,entries.get(value,{}))
        if not entry:
            warnings.append(f"Skipped {value}. The item is unavailable or belongs to another game.")
            continue
        items.append(entry)
    if not items:
        raise ValueError("No public Project Zomboid items found. Check the link and visibility.")
    return dict(items=items,warnings=warnings)
