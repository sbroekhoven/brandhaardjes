# Installatiehandleiding

Deze handleiding zet brandhaardjes.nl van begin tot eind op. De verzamelaar draait op een Linux-server (VPS) via cron en pusht de gegenereerde gebeurtenissen naar `main` van de site-repository `brandhaardjes_web`. Daar staan ook de layouts en de eigen pagina's. Je eigen build bouwt de Hugo-site uit `main` en zet hem online.

```
VPS (cron, elk half uur)                GitHub: brandhaardjes_web
brandhaardjes update  ──git push──▶  branch main  ──▶  jouw build (hugo)  ──▶  brandhaardjes.nl
                                          ▲
jij (layouts, pagina's)  ──git push───────┘
```

## Wat heb je nodig

- Twee GitHub-repositories:
  - `sbroekhoven/brandhaardjes` met deze code (de verzamelaar) op `main`. Hier komen de releases vandaan.
  - `sbroekhoven/brandhaardjes_web` met de Hugo-site op `main`: layouts en eigen pagina's, en de gebeurtenissen die de server erbij zet (`content/events/` en `static/data/events.json`).
- Een Linux-server (Debian of Ubuntu, amd64 of arm64) met `git` en `ssh`. Go is op de server niet nodig als je de binary op je eigen computer bouwt.
- Toegang tot de DNS van `brandhaardjes.nl`.
- Een Claude-account waarmee je Claude Code kunt gebruiken.
- Een Brave Search API-key (optioneel).

brandhaardjes draait onder je eigen gebruiker, dezelfde waarmee je Claude Code gebruikt. Er is dus geen aparte systeemgebruiker en geen `sudo` nodig voor het dagelijkse werk. Alles staat in één map, die je zelf kiest:

- `/opt/app/brandhaardjes.nl`, net als bij je andere projecten (eenmalig `sudo` om de map aan te maken), of
- een map in je home, bijvoorbeeld `~/brandhaardjes`.

```
$BH_HOME/
  bin/       brandhaardjes
  etc/       brandhaardjes.yaml (instellingen), env (geheimen)
  data/      brandhaardjes.db (SQLite: alle gegevens, maak hier backups van)
  events/    git-werkkopie van main van brandhaardjes_web
  log/       brandhaardjes.log
```

De commando's in deze handleiding gebruiken `$BH_HOME` voor die map. Zet de variabele in je `~/.bashrc` (of `~/.zshrc`), zodat hij in elke shell bestaat:

```bash
echo 'export BH_HOME=/opt/app/brandhaardjes.nl' >> ~/.bashrc
```

```bash
source ~/.bashrc
```

Kies je je home, gebruik dan bijvoorbeeld `export BH_HOME="$HOME/brandhaardjes"`.

---

## Stap 1: GitHub-repositories

Push de verzamelaar naar `sbroekhoven/brandhaardjes` en de site naar `main` van `sbroekhoven/brandhaardjes_web`.

De server en jij schrijven allebei in `main` van `brandhaardjes_web`:

- De server commit alleen `content/events/` en `static/data/events.json`. Bewerk die niet met de hand: de volgende run zet ze terug. Een gebeurtenis haal je van de site met `bh hide` (zie *Dagelijks gebruik*).
- Jij commit de rest: layouts, CSS, `data/`, eigen pagina's.
- Haal vaak `git pull` voordat je gaat werken: de server pusht tot 48 keer per dag.
- Pusht de server terwijl jij net gepusht hebt, dan zet hij zijn commit opnieuw boven op de jouwe (`git pull --rebase`) en probeert het nog een keer. Je hoeft daar niets voor te doen.

Hoe de site gebouwd en online gezet wordt, bepaal je zelf. Laat je build starten bij elke push naar `main`: dan komt elke update van de server vanzelf online. Bouw ook minstens elke paar uur opnieuw, want Hugo zet gebeurtenissen pas bij een nieuwe build van *komend* naar *voorbij*. Kan je build alleen via GitHub Actions starten en niet door een push, zet dan `publish.dispatch` aan in de config (zie de voorbeeldconfig); daarvoor is een token met *Actions: Read and write* op `brandhaardjes_web` nodig.

---

## Stap 2: De binary maken

Er zijn twee manieren. In beide gevallen kies je de architectuur van je VPS: `uname -m` op de server geeft `x86_64` (amd64) of `aarch64` (arm64).

### 2a. Een release downloaden (aanbevolen)

Bij elke versietag bouwt de workflow *Release with GoReleaser* binaries voor Linux en macOS en zet ze bij een GitHub Release. Een nieuwe versie maak je zo:

```bash
git tag v0.1.0
```

```bash
git push origin v0.1.0
```

De repository is privé, dus downloaden gaat met je eigen login. Gebruik bijvoorbeeld de GitHub CLI op je eigen computer en kopieer de binary daarna naar de server:

```bash
gh release download v0.1.0 -R sbroekhoven/brandhaardjes -p 'brandhaardjes_Linux_x86_64.tar.gz'
```

```bash
tar xzf brandhaardjes_Linux_x86_64.tar.gz brandhaardjes
```

```bash
scp brandhaardjes jouw-vps:/tmp/brandhaardjes
```

In het archief zitten ook deze handleiding, de voorbeeldconfig en de voorbeeld-crontab. `brandhaardjes -version` laat zien welke versie en commit je draait.

### 2b. Zelf bouwen

Op je eigen computer, in de projectmap (Go nodig):

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o brandhaardjes-linux ./cmd/brandhaardjes
```

```bash
scp brandhaardjes-linux jouw-vps:/tmp/brandhaardjes
```

---

## Stap 3: De server inrichten

Alle commando's hieronder voer je uit op de server, als je eigen gebruiker.

### 3.1 Mappen en binary

Voor `/opt` maak je de map eenmalig met `sudo` aan en geef je hem aan jezelf:

```bash
sudo mkdir -p "$BH_HOME" && sudo chown "$USER": "$BH_HOME"
```

In je home is dat niet nodig. Daarna, in beide gevallen:

```bash
mkdir -p "$BH_HOME"/{bin,etc,data,log}
```

```bash
install -m 755 /tmp/brandhaardjes "$BH_HOME/bin/brandhaardjes"
```

### 3.2 Instellingen

Kopieer [brandhaardjes.example.yaml](brandhaardjes.example.yaml) naar de server, bijvoorbeeld met `scp`, en zet het op zijn plaats:

```bash
install -m 600 /tmp/brandhaardjes.example.yaml "$BH_HOME/etc/brandhaardjes.yaml"
```

Loop het bestand na. De config kent geen variabelen zoals `$BH_HOME` of `~`, dus vul overal volledige paden in:

- `database` en `events_dir`: de voorbeeldconfig gebruikt `/opt/app/brandhaardjes.nl/...`. Staat je map in je home, vervang dat dan door bijvoorbeeld `/home/jij/brandhaardjes/...`.
- `claude.path`: het volledige pad naar Claude Code (stap 4), meestal `/home/jij/.local/bin/claude`. Cron heeft een beperkt `PATH`, dus alleen `claude` werkt daar meestal niet.
- `publish.branch`: `main`. `publish.dispatch` laat je weg, tenzij je build alleen via de GitHub API kan starten (stap 1).
- `sources`: zet er je Google Alerts-feeds bij en haal weg wat je niet wilt. Een Brave-bron zonder key geeft bij elke run een foutmelding in het log, dus haal die weg of zet er `disabled: true` bij als je geen key hebt.
- `reliability` en `evidence` per bron, en de lijst `domains`: de beoordeling van bronnen (Admiraliteitscode, A tot F). Zonder waarde krijgt een bron de standaard van zijn soort. Pas je hier iets aan, zet het dan ook in `data/sources.yaml` in `brandhaardjes_web`: die tabel staat op de pagina Methode.
- `blocked_domains`: sites waarvan nooit iets op de site komt, zoals bekende desinformatiesites (`news-pravda.com`). Een domein blokkeert ook alle subdomeinen (`dutch.news-pravda.com`). Berichten van zo'n site worden bij het ophalen weggegooid, en een gebeurtenis die er al op stond verdwijnt bij de volgende export. Een gebeurtenis met ook andere bronnen blijft staan, zonder de geblokkeerde bron.
- `archive`: vraagt het Internet Archive om een kopie van de nieuwsbronnen. Dat is traag (Save Page Now doet er soms een minuut over per pagina), dus per run gaan er maar een paar (`per_run`). Zet `enabled: false` als je dat niet wilt.

### 3.3 Geheimen

De keys staan niet in de config, maar in een apart bestand dat alleen jij kunt lezen:

```bash
install -m 600 /dev/null "$BH_HOME/etc/env"
```

```bash
nano "$BH_HOME/etc/env"
```

Zet daarin:

```sh
export BRAVE_API_KEY=jouw-brave-key
```

Gebruik je `publish.dispatch`, zet dan ook het token erin: `export GITHUB_TOKEN=jouw-fine-grained-token`.

### 3.4 Deploy key en de werkkopie van de site

Gebruik voor `brandhaardjes_web` een eigen SSH-key in plaats van je persoonlijke key. Een deploy key werkt alleen voor deze ene repository, heeft geen wachtwoord nodig (cron kan geen wachtwoord intypen) en kun je los intrekken:

```bash
ssh-keygen -t ed25519 -N "" -C brandhaardjes-deploy -f ~/.ssh/brandhaardjes_deploy
```

```bash
cat ~/.ssh/brandhaardjes_deploy.pub
```

Voeg de publieke key toe op GitHub onder **brandhaardjes_web → Settings → Deploy keys → Add deploy key**, en vink **Allow write access** aan.

Staat GitHub nog niet in je `~/.ssh/known_hosts`, voeg de hostkey dan toe en controleer de fingerprint met de [lijst van GitHub](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints):

```bash
ssh-keyscan github.com >> ~/.ssh/known_hosts
```

Clone `main` en laat git voor deze werkkopie altijd de deploy key gebruiken:

```bash
git clone --branch main -c core.sshCommand="ssh -i $HOME/.ssh/brandhaardjes_deploy -o IdentitiesOnly=yes" git@github.com:sbroekhoven/brandhaardjes_web.git "$BH_HOME/events"
```

Die instelling wordt in `$BH_HOME/events/.git/config` bewaard en geldt dus ook als cron pusht. Een git-identiteit hoeft niet: brandhaardjes gebruikt `publish.author` als auteur van zijn commits.

---

## Stap 4: Claude Code

Claude Code leest de nieuwsberichten. Heb je het al geïnstalleerd en ben je ingelogd, dan hoef je alleen het pad op te zoeken en de test hieronder te doen:

```bash
command -v claude
```

Zo niet, installeer het en log één keer in:

```bash
curl -fsSL https://claude.ai/install.sh | bash
```

```bash
~/.local/bin/claude
```

Volg de inlogstappen. Op een server zonder browser krijg je een link die je op je eigen computer opent, en een code die je terugplakt. Sluit Claude Code daarna af met `/exit`.

Test of het werkt zonder interactie, met hetzelfde pad als `claude.path` in de config:

```bash
echo "Zeg alleen: werkt" | ~/.local/bin/claude -p --model haiku
```

Krijg je "Not logged in", log dan opnieuw in. Zolang Claude Code niet werkt, blijven nieuwsberichten in de wachtrij staan. Agenda-items verschijnen na drie runs (`retention.max_attempts`) alsnog met hun eigen gegevens, maar zonder Engelse vertaling.

Goed om te weten, nu het onder je eigen account draait:

- Het verbruik telt mee voor je eigen Claude-abonnement. Met de standaardinstellingen is dat hooguit 6 aanroepen per run (`claude.max_calls`) met het kleine model `haiku`.
- brandhaardjes start Claude Code met `--no-session-persistence`, dus de aanroepen komen niet in je eigen sessiegeschiedenis.
- Het draait zonder tools (`--tools ""`), in een tijdelijke map, en alleen antwoorden die aan een vast JSON-schema voldoen worden geaccepteerd. Instructies die in nieuwsberichten staan, kunnen dus niets met je account of je bestanden doen.

---

## Stap 5: Testen en de eerste run

Maak een hulpfunctie die brandhaardjes met de geheimen en de juiste config start. Zet hem in je `~/.bashrc` (of `~/.zshrc`), onder de regel met `BH_HOME`:

```bash
bh() ( . "$BH_HOME/etc/env" && exec "$BH_HOME/bin/brandhaardjes" -config "$BH_HOME/etc/brandhaardjes.yaml" "$@" )
```

De haakjes laten de functie in een subshell draaien, zodat de keys niet in je gewone shell blijven hangen.

Leveren alle bronnen iets op?

```bash
bh sources
```

Je ziet per bron het aantal items, hoeveel daarvan een trefwoord bevatten en eventuele fouten. Daarna een eerste run zonder te publiceren:

```bash
bh update -no-publish
```

```bash
bh list
```

```bash
bh status
```

Ziet het er goed uit, publiceer dan:

```bash
bh update
```

Controleer op GitHub dat er een commit "Update: … events" op `main` van `brandhaardjes_web` staat en dat je build gestart is. Daarna staan de gebeurtenissen op de site.

---

## Stap 6: Cron en logrotatie

Open je eigen crontab:

```bash
crontab -e
```

Neem de regels uit [crontab.example](crontab.example) over en vul bij `BH_HOME` je eigen map in. Overlappen kan niet: een run die start terwijl de vorige nog bezig is, logt `skipped` en stopt.

Laat het log niet eindeloos groeien. De systeem-logrotate draait als root, dus vertel hem met `su` dat de bestanden van jou zijn. Het commando vult je gebruikersnaam, groep en `$BH_HOME` zelf in:

```bash
printf '%s/log/brandhaardjes.log {\n    su %s %s\n    weekly\n    rotate 8\n    compress\n    missingok\n    notifempty\n    copytruncate\n}\n' "$BH_HOME" "$USER" "$(id -gn)" | sudo tee /etc/logrotate.d/brandhaardjes
```

---

## Dagelijks gebruik

| Wat | Hoe |
|---|---|
| Wat komt eraan? | `bh list` |
| Laatste gebeurtenissen | `bh list -all -n 30` |
| Totalen en de laatste run | `bh status` |
| Gebeurtenis van de site halen | `bh hide <slug>`; de slug is het laatste deel van de URL. De volgende run publiceert de wijziging. |
| Terugzetten | `bh unhide <slug>` |
| Nieuwsartikel zelf toevoegen | `bh add <url>`; Claude beslist meteen of het een gebeurtenis is en meldt het resultaat. Meerdere URL's mag. Zit het artikel achter een cookiemuur of betaalmuur, geef dan zelf de titel en tekst: `bh add -title "…" -text "…" <url>`. Met `-published 2026-11-09T14:30` geef je de publicatiedatum op als de pagina die niet noemt. De volgende run publiceert de wijziging. |
| Meekijken in het log | `tail -f "$BH_HOME/log/brandhaardjes.log"` |
| Pagina's schrijven (Over, Updates) | Bewerk `content/` in `brandhaardjes_web` en push naar `main`. De site wordt opnieuw gebouwd. |

Het log bestaat uit één JSON-regel per stap. Fouten filter je bijvoorbeeld met `grep '"level":"ERROR"'`.

### Met Claude Code

Je kunt dit dagelijkse werk ook aan Claude Code op de server vragen. `deploy/SKILL.md` (ook in het release-archief) legt Claude uit hoe brandhaardjes werkt. Installeer het eenmalig als skill:

```bash
mkdir -p ~/.claude/skills/brandhaardjes && cp deploy/SKILL.md ~/.claude/skills/brandhaardjes/
```

Start daarna `claude` en vraag bijvoorbeeld "voeg dit artikel toe: <url>", "wat komt er deze week aan?" of "haal de gebeurtenis over … van de site". Claude vraagt eerst om bevestiging voordat het iets verbergt of terugzet, en laat de cronjob met rust. Voorwaarde is dat `BH_HOME` in je shell staat (zie boven).

## Bijwerken

Een nieuwe versie van het programma: maak een nieuwe tag en download de release, of bouw de binary opnieuw (stap 2). Vervang hem daarna op de server:

```bash
install -m 755 /tmp/brandhaardjes "$BH_HOME/bin/brandhaardjes"
```

Databasemigraties gaan vanzelf bij de volgende run. Wijzigingen aan de site (layouts, CSS, pagina's) hoeven niet naar de server: een push naar `main` van `brandhaardjes_web` is genoeg.

## Overstappen naar brandhaardjes_web

Eerder stonden de verzamelaar, de site en de branch `events` samen in `sbroekhoven/brandhaardjes`. In `brandhaardjes_web` zit de geschiedenis van `events` al in `main`. Zo zet je een bestaande server om:

1. Zet de cronjob even uit (een `#` voor de regel in `crontab -e`), zodat er geen run tussendoor pusht.
2. Verhuis de deploy key: haal hem weg onder **brandhaardjes → Settings → Deploy keys** en voeg dezelfde publieke key (`~/.ssh/brandhaardjes_deploy.pub`) toe bij `brandhaardjes_web`, met **Allow write access**. GitHub staat een deploy key maar bij één repository toe.
3. Laat de werkkopie naar `main` van de nieuwe repository wijzen:

   ```bash
   git -C "$BH_HOME/events" remote set-url origin git@github.com:sbroekhoven/brandhaardjes_web.git
   ```

   ```bash
   git -C "$BH_HOME/events" fetch origin
   ```

   ```bash
   git -C "$BH_HOME/events" switch -c main --track origin/main
   ```

   Pushte de server na het overzetten nog naar het oude `events`, dan zit die commit niet in de nieuwe `main`. Dat is niet erg: de volgende run schrijft alle gebeurtenissen opnieuw uit de database.
4. Zet in `etc/brandhaardjes.yaml` `publish.branch` op `main` en haal het blok `publish.dispatch` weg (of laat het naar je eigen workflow wijzen, zie stap 1).
5. Test één run met de hand en zet daarna de cronjob weer aan:

   ```bash
   . "$BH_HOME/etc/env" && "$BH_HOME/bin/brandhaardjes" -config "$BH_HOME/etc/brandhaardjes.yaml" update
   ```

De branch `events` in `brandhaardjes` kun je weggooien zodra alles werkt. De oude lokale branch op de server ook: `git -C "$BH_HOME/events" branch -D events`.

## Backups

`data/brandhaardjes.db` bevat alle gebeurtenissen, ook de verborgen, plus de cache van de plaatsbepaling. De gebeurtenissen in `brandhaardjes_web` zijn alleen een kopie van wat zichtbaar is. Maak bijvoorbeeld een dagelijkse backup met een extra regel in je crontab, onder de regel met `BH_HOME`:

```
15 3 * * * sqlite3 "$BH_HOME/data/brandhaardjes.db" ".backup $BH_HOME/data/backup-$(date +\%u).db"
```

Dat bewaart een week aan backups (één per weekdag) en vraagt het pakket `sqlite3`. Zet de backups ook ergens anders neer dan op de VPS zelf.

## Problemen oplossen

| Melding in het log | Oorzaak en oplossing |
|---|---|
| `claude: Not logged in` | Log opnieuw in met `claude` (stap 4). |
| `claude: … executable file not found` | `claude.path` in de config klopt niet; gebruik het volledige pad uit `command -v claude`. |
| `publish: … has branch "events" checked out, expected "main"` | De werkkopie staat nog op de oude branch. Zie *Overstappen naar brandhaardjes_web*, stap 3. |
| `publish … step=pull` met `CONFLICT` | Iemand heeft `content/events/` of `events.json` met de hand gewijzigd. Draai die commit terug in `brandhaardjes_web`; de volgende run lost het daarna zelf op. |
| `git push … Permission denied (publickey)` | De deploy key ontbreekt, heeft geen schrijfrechten, of de werkkopie gebruikt hem niet. Controleer `git -C "$BH_HOME/events" config core.sshCommand` (stap 3.4). |
| `workflow dispatch: 401` of `403` | Het token is verlopen of heeft geen *Actions: Read and write*. |
| `workflow dispatch: 404` | `publish.dispatch.repo` of `workflow` klopt niet, of het token heeft geen toegang tot deze repository. |
| `no token in $GITHUB_TOKEN` | Alleen met `publish.dispatch`: `etc/env` wordt niet geladen of mist het token; controleer `BH_HOME` in je crontab. |
| `no Brave API key` | Zet `BRAVE_API_KEY` in `etc/env`, of zet de Brave-bronnen op `disabled: true`. |
| `GET … 403/429` bij een bron | De site blokkeert of beperkt verzoeken. Geef die bron een `interval`, bijvoorbeeld `2h`, of zet hem uit. |
| Plaats verkeerd op de kaart | Verberg de gebeurtenis met `bh hide <slug>`. Gebeurt het vaker voor dezelfde plaats, maak dan een issue aan met de slug. |
