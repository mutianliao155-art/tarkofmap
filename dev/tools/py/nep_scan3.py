import json
j = json.load(open("C:/Users/XOS/Documents/deepseek-harness/default-workspace/nep_maps_dump.json", encoding="utf-8"))
for m in j["maps"]:
    d = m["detail"]
    if d.get("normalizedName") in ("the-lab","the-labyrinth","icebreaker"):
        print("====", repr(d.get("normalizedName")), d.get("projection"), "minZoom", d.get("minZoom"), "maxZoom", d.get("maxZoom"))
        print("  transform", d.get("transform"), "coordRot", d.get("coordinateRotation"), "bounds", d.get("bounds"))
        print("  tilePath", d.get("tilePath"), "tileFormat", d.get("tileFormat"), "tileSize", d.get("tileSize"), "tileScale", d.get("tileScale"))
        print("  svgPath", d.get("svgPath"), "svgLayer", d.get("svgLayer"))
        print("  height", d.get("height"), "width", d.get("width"), "tileDirs", d.get("tileDirs"))
        print("  layerKeys", [k for k in d.keys()])
        for L in d.get("layers") or []:
            print("   layer", json.dumps({k: L[k] for k in L if k in ('key','name','tilePath','svgLayer','extents','height','id')}, ensure_ascii=False)[:300])
