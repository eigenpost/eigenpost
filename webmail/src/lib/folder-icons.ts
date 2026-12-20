/**
 * The icons a folder can have, and finding them by word. Preferences keep their names
 * (`folderIcons:<accountId>`), so a name here never changes. Each one's phrase (`icons.json`) is
 * its label, then the other words it is found by: "Receipt|bill|invoice".
 */
import {
  ArchiveIcon,
  AtSignIcon,
  BabyIcon,
  BedDoubleIcon,
  BellIcon,
  BikeIcon,
  BookOpenIcon,
  BookmarkIcon,
  BotIcon,
  BriefcaseIcon,
  BugIcon,
  Building2Icon,
  CakeIcon,
  CalculatorIcon,
  CalendarIcon,
  CameraIcon,
  CarIcon,
  ChartColumnIcon,
  CircleCheckIcon,
  ClipboardListIcon,
  ClockIcon,
  CloudIcon,
  CodeIcon,
  CoffeeIcon,
  CoinsIcon,
  CreditCardIcon,
  DatabaseIcon,
  DumbbellIcon,
  FactoryIcon,
  FileTextIcon,
  FilmIcon,
  FlagIcon,
  FlaskConicalIcon,
  FolderIcon,
  Gamepad2Icon,
  GemIcon,
  GiftIcon,
  GlobeIcon,
  GraduationCapIcon,
  HandshakeIcon,
  HeadphonesIcon,
  HeartIcon,
  HouseIcon,
  IdCardIcon,
  ImageIcon,
  InboxIcon,
  KeyRoundIcon,
  LandmarkIcon,
  LaptopIcon,
  LeafIcon,
  LightbulbIcon,
  LockIcon,
  LuggageIcon,
  MailIcon,
  MapIcon,
  MegaphoneIcon,
  MessageCircleIcon,
  MicIcon,
  MountainIcon,
  MusicIcon,
  NewspaperIcon,
  PackageIcon,
  PaletteIcon,
  PaperclipIcon,
  PawPrintIcon,
  PenLineIcon,
  PhoneIcon,
  PiggyBankIcon,
  PillIcon,
  PinIcon,
  PlaneIcon,
  PlugIcon,
  PresentationIcon,
  PuzzleIcon,
  ReceiptIcon,
  RocketIcon,
  RssIcon,
  ScaleIcon,
  SendIcon,
  ServerIcon,
  SettingsIcon,
  ShieldAlertIcon,
  ShipIcon,
  ShoppingBagIcon,
  ShoppingCartIcon,
  SmartphoneIcon,
  SmileIcon,
  SquareTerminalIcon,
  StarIcon,
  StethoscopeIcon,
  StoreIcon,
  SunIcon,
  TagIcon,
  TargetIcon,
  TicketIcon,
  TrainFrontIcon,
  Trash2Icon,
  TrophyIcon,
  TruckIcon,
  UsersIcon,
  UtensilsIcon,
  VideoIcon,
  WalletIcon,
  WineIcon,
  WrenchIcon,
  ZapIcon,
  type LucideIcon,
} from 'lucide-react'
import { t, type TranslationKey } from '@/i18n'
import english from '@/i18n/locales/en/icons.json'
import { foldedText } from '@/lib/folded-text'

export const FOLDER_ICONS = {
  folder: { Icon: FolderIcon, words: 'icons.folder' },
  star: { Icon: StarIcon, words: 'icons.star' },
  heart: { Icon: HeartIcon, words: 'icons.heart' },
  bookmark: { Icon: BookmarkIcon, words: 'icons.bookmark' },
  tag: { Icon: TagIcon, words: 'icons.tag' },
  bell: { Icon: BellIcon, words: 'icons.bell' },
  flag: { Icon: FlagIcon, words: 'icons.flag' },
  pin: { Icon: PinIcon, words: 'icons.pin' },
  check: { Icon: CircleCheckIcon, words: 'icons.check' },
  clock: { Icon: ClockIcon, words: 'icons.clock' },
  calendar: { Icon: CalendarIcon, words: 'icons.calendar' },
  inbox: { Icon: InboxIcon, words: 'icons.inbox' },
  send: { Icon: SendIcon, words: 'icons.send' },
  file: { Icon: FileTextIcon, words: 'icons.file' },
  archive: { Icon: ArchiveIcon, words: 'icons.archive' },
  trash: { Icon: Trash2Icon, words: 'icons.trash' },
  shield: { Icon: ShieldAlertIcon, words: 'icons.shield' },
  mail: { Icon: MailIcon, words: 'icons.mail' },
  at: { Icon: AtSignIcon, words: 'icons.at' },
  chat: { Icon: MessageCircleIcon, words: 'icons.chat' },
  phone: { Icon: PhoneIcon, words: 'icons.phone' },
  video: { Icon: VideoIcon, words: 'icons.video' },
  megaphone: { Icon: MegaphoneIcon, words: 'icons.megaphone' },
  rss: { Icon: RssIcon, words: 'icons.rss' },
  newspaper: { Icon: NewspaperIcon, words: 'icons.newspaper' },
  paperclip: { Icon: PaperclipIcon, words: 'icons.paperclip' },
  lock: { Icon: LockIcon, words: 'icons.lock' },
  key: { Icon: KeyRoundIcon, words: 'icons.key' },
  briefcase: { Icon: BriefcaseIcon, words: 'icons.briefcase' },
  building: { Icon: Building2Icon, words: 'icons.building' },
  people: { Icon: UsersIcon, words: 'icons.people' },
  handshake: { Icon: HandshakeIcon, words: 'icons.handshake' },
  id: { Icon: IdCardIcon, words: 'icons.id' },
  presentation: { Icon: PresentationIcon, words: 'icons.presentation' },
  chart: { Icon: ChartColumnIcon, words: 'icons.chart' },
  clipboard: { Icon: ClipboardListIcon, words: 'icons.clipboard' },
  pen: { Icon: PenLineIcon, words: 'icons.pen' },
  target: { Icon: TargetIcon, words: 'icons.target' },
  rocket: { Icon: RocketIcon, words: 'icons.rocket' },
  factory: { Icon: FactoryIcon, words: 'icons.factory' },
  scales: { Icon: ScaleIcon, words: 'icons.scales' },
  receipt: { Icon: ReceiptIcon, words: 'icons.receipt' },
  bank: { Icon: LandmarkIcon, words: 'icons.bank' },
  wallet: { Icon: WalletIcon, words: 'icons.wallet' },
  card: { Icon: CreditCardIcon, words: 'icons.card' },
  coins: { Icon: CoinsIcon, words: 'icons.coins' },
  piggybank: { Icon: PiggyBankIcon, words: 'icons.piggybank' },
  calculator: { Icon: CalculatorIcon, words: 'icons.calculator' },
  cart: { Icon: ShoppingCartIcon, words: 'icons.cart' },
  bag: { Icon: ShoppingBagIcon, words: 'icons.bag' },
  store: { Icon: StoreIcon, words: 'icons.store' },
  package: { Icon: PackageIcon, words: 'icons.package' },
  truck: { Icon: TruckIcon, words: 'icons.truck' },
  gift: { Icon: GiftIcon, words: 'icons.gift' },
  ticket: { Icon: TicketIcon, words: 'icons.ticket' },
  school: { Icon: GraduationCapIcon, words: 'icons.school' },
  book: { Icon: BookOpenIcon, words: 'icons.book' },
  flask: { Icon: FlaskConicalIcon, words: 'icons.flask' },
  code: { Icon: CodeIcon, words: 'icons.code' },
  terminal: { Icon: SquareTerminalIcon, words: 'icons.terminal' },
  bug: { Icon: BugIcon, words: 'icons.bug' },
  server: { Icon: ServerIcon, words: 'icons.server' },
  database: { Icon: DatabaseIcon, words: 'icons.database' },
  cloud: { Icon: CloudIcon, words: 'icons.cloud' },
  globe: { Icon: GlobeIcon, words: 'icons.globe' },
  robot: { Icon: BotIcon, words: 'icons.robot' },
  laptop: { Icon: LaptopIcon, words: 'icons.laptop' },
  smartphone: { Icon: SmartphoneIcon, words: 'icons.smartphone' },
  gear: { Icon: SettingsIcon, words: 'icons.gear' },
  wrench: { Icon: WrenchIcon, words: 'icons.wrench' },
  plug: { Icon: PlugIcon, words: 'icons.plug' },
  zap: { Icon: ZapIcon, words: 'icons.zap' },
  idea: { Icon: LightbulbIcon, words: 'icons.idea' },
  plane: { Icon: PlaneIcon, words: 'icons.plane' },
  train: { Icon: TrainFrontIcon, words: 'icons.train' },
  car: { Icon: CarIcon, words: 'icons.car' },
  bike: { Icon: BikeIcon, words: 'icons.bike' },
  ship: { Icon: ShipIcon, words: 'icons.ship' },
  bed: { Icon: BedDoubleIcon, words: 'icons.bed' },
  luggage: { Icon: LuggageIcon, words: 'icons.luggage' },
  map: { Icon: MapIcon, words: 'icons.map' },
  mountain: { Icon: MountainIcon, words: 'icons.mountain' },
  sun: { Icon: SunIcon, words: 'icons.sun' },
  house: { Icon: HouseIcon, words: 'icons.house' },
  baby: { Icon: BabyIcon, words: 'icons.baby' },
  paw: { Icon: PawPrintIcon, words: 'icons.paw' },
  leaf: { Icon: LeafIcon, words: 'icons.leaf' },
  food: { Icon: UtensilsIcon, words: 'icons.food' },
  coffee: { Icon: CoffeeIcon, words: 'icons.coffee' },
  wine: { Icon: WineIcon, words: 'icons.wine' },
  cake: { Icon: CakeIcon, words: 'icons.cake' },
  health: { Icon: StethoscopeIcon, words: 'icons.health' },
  pill: { Icon: PillIcon, words: 'icons.pill' },
  dumbbell: { Icon: DumbbellIcon, words: 'icons.dumbbell' },
  trophy: { Icon: TrophyIcon, words: 'icons.trophy' },
  music: { Icon: MusicIcon, words: 'icons.music' },
  headphones: { Icon: HeadphonesIcon, words: 'icons.headphones' },
  mic: { Icon: MicIcon, words: 'icons.mic' },
  camera: { Icon: CameraIcon, words: 'icons.camera' },
  image: { Icon: ImageIcon, words: 'icons.image' },
  film: { Icon: FilmIcon, words: 'icons.film' },
  palette: { Icon: PaletteIcon, words: 'icons.palette' },
  games: { Icon: Gamepad2Icon, words: 'icons.games' },
  puzzle: { Icon: PuzzleIcon, words: 'icons.puzzle' },
  gem: { Icon: GemIcon, words: 'icons.gem' },
  smile: { Icon: SmileIcon, words: 'icons.smile' },
} as const satisfies Record<string, { Icon: LucideIcon; words: TranslationKey }>

export type FolderIconName = keyof typeof FOLDER_ICONS

const NAMES = Object.keys(FOLDER_ICONS) as FolderIconName[]

export function isFolderIcon(name: string | undefined): name is FolderIconName {
  return name !== undefined && Object.hasOwn(FOLDER_ICONS, name)
}

export function folderIconLabel(name: FolderIconName): string {
  return t(FOLDER_ICONS[name].words).split('|')[0]
}

/** In the person's language, then English: people name folders in both. */
function wordsOf(name: FolderIconName): string[] {
  const { words } = FOLDER_ICONS[name]
  return `${t(words)}|${english[words]}`.split('|').map(foldedText)
}

/** The icons every word of `query` finds, a whole word first, then a word's start; all for a blank one. */
export function findFolderIcons(query: string): FolderIconName[] {
  const typed = foldedText(query).split(/\s+/).filter(Boolean)
  const found = NAMES.map((name) => ({ name, words: wordsOf(name) })).filter(({ words }) =>
    typed.every((part) => words.some((word) => word.includes(part))),
  )
  if (typed.length === 0) return NAMES
  const rank = (words: string[]) => (words.includes(typed[0]) ? 0 : words.some((word) => word.startsWith(typed[0])) ? 1 : 2)
  return found.sort((a, b) => rank(a.words) - rank(b.words)).map(({ name }) => name)
}

/** Written without spaces between words, so a word is looked for inside the name. */
const UNSPACED = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u

/** Up to `most` icons whose words the folder's name holds ("Tax receipts"). */
export function suggestFolderIcons(folderName: string, most = 8): FolderIconName[] {
  const name = foldedText(folderName)
  const parts = name.split(/[^\p{L}\p{N}]+/u).filter(Boolean)
  const holds = (word: string) => {
    if (word.includes(' ')) return ` ${parts.join(' ')} `.includes(` ${word} `)
    if (UNSPACED.test(word)) return name.includes(word)
    // Plurals and endings ("Rechnungen"), but a short word must match whole: "car" isn't in "Carol".
    return parts.some((part) => part === word || part === `${word}s` || (word.length >= 4 && part.startsWith(word)))
  }
  return NAMES.filter((icon) => wordsOf(icon).some(holds)).slice(0, most)
}
