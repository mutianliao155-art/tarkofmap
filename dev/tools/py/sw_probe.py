import json
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))["data"]["maps"]
items = json.load(open(W + "/td_items_zh.json", encoding="utf-8"))["data"]
def nm(i):
    return items.get(i + " Name")
want = [("56f40101d2720b2a4d8b45d6","ex_customs_pmc_flare"),("5714dbc024597771384a510d","ex_interchange_pmc_sniper"),("55f2d3fd4bdc2d5f408b4567","Gate_o"),("69af492a4819ea4ba10a69c5","Heli")]
for mid, name in want:
    for e in full[mid]["extracts"]:
        if e["name"] == name:
            print(name, json.dumps({k:v for k,v in e.items() if k in ("faction","switch","switches","transferItem","position","top","bottom")}, ensure_ascii=False))
            if e.get("transferItem"): print("   item name:", nm(e["transferItem"]["item"]))
# switch structure
cm = full["56f40101d2720b2a4d8b45d6"]
sw = cm.get("switches", [])
print("customs switches", len(sw), json.dumps(sw[:3], ensure_ascii=False)[:400])
ids = set()
for e in cm["extracts"]:
    for sid in (e.get("switches") or []):
        ids.add(sid)
print("switch ids used by exits", len(ids))
print("found:", [(s.get("id"), (s.get("position") or {})) for s in sw if s.get("id") in ids][:5])
