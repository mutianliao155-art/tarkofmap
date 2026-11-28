import json
j = json.load(open("C:/Users/XOS/Documents/deepseek-harness/default-workspace/nep_maps_dump.json", encoding="utf-8"))
for m in j["maps"]:
    d = m["detail"]
    if d.get("normalizedName") == "the-labyrinth":
        print("tilePath", d.get("tilePath"), "tileSize", d.get("tileSize"), "minZoom", d.get("minZoom"), "maxZoom", d.get("maxZoom"))
        print("transform", d.get("transform"), "coordRot", d.get("coordinateRotation"), "bounds", d.get("bounds"))
        print("layers", [(l.get("name"), l.get("tilePath"), l.get("extents")) for l in (d.get("layers") or [])])
