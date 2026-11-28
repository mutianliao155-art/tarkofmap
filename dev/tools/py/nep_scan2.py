import json
j = json.load(open("C:/Users/XOS/Documents/deepseek-harness/default-workspace/nep_maps_dump.json", encoding="utf-8"))
maps = j["maps"]
print(type(maps), len(maps))
first = maps[0] if isinstance(maps, list) else next(iter(maps.values()))
print(json.dumps(first, ensure_ascii=False)[:900])
print("---names---")
for m in (maps if isinstance(maps, list) else maps.values()):
    print(m.get("id"), "|", m.get("normalizedName"), "|", m.get("name"), "| tile:", m.get("tilePath"), "| w/h:", m.get("width"), m.get("height"))
