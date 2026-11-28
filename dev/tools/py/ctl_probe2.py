p = r"C:\Users\XOS\AppData\Roaming\Battlestate Games\Escape from Tarkov\Settings\Control.ini"
data = open(p, encoding="utf-8", errors="replace").read().splitlines()
print("\n".join(data[1262:1282]))
print("---- 1000-1020 ----")
print("\n".join(data[1000:1012]))
