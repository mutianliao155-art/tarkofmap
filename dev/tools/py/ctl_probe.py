p = r"C:\Users\XOS\AppData\Roaming\Battlestate Games\Escape from Tarkov\Settings\Control.ini"
data = open(p, encoding="utf-8", errors="replace").read().splitlines()
for i, line in enumerate(data):
    if "creenshot" in line or "PrintScreen" in line or "F12" in line:
        print(i, repr(line))
