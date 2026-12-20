/** The icons a folder can have. Preferences keep their names (`folderIcons:<accountId>`), so a
 * name here never changes. */
import {
  BellIcon,
  BookmarkIcon,
  BriefcaseIcon,
  Building2Icon,
  CalendarIcon,
  CameraIcon,
  CarIcon,
  CodeIcon,
  FolderIcon,
  Gamepad2Icon,
  GraduationCapIcon,
  HeartIcon,
  HouseIcon,
  KeyRoundIcon,
  LandmarkIcon,
  LightbulbIcon,
  MusicIcon,
  NewspaperIcon,
  PlaneIcon,
  ReceiptIcon,
  ShoppingCartIcon,
  StarIcon,
  TagIcon,
  UsersIcon,
  type LucideIcon,
} from 'lucide-react'

export const FOLDER_ICONS = {
  folder: { Icon: FolderIcon, label: 'shell.folderIcon.icons.folder' },
  star: { Icon: StarIcon, label: 'shell.folderIcon.icons.star' },
  heart: { Icon: HeartIcon, label: 'shell.folderIcon.icons.heart' },
  bookmark: { Icon: BookmarkIcon, label: 'shell.folderIcon.icons.bookmark' },
  tag: { Icon: TagIcon, label: 'shell.folderIcon.icons.tag' },
  bell: { Icon: BellIcon, label: 'shell.folderIcon.icons.bell' },
  briefcase: { Icon: BriefcaseIcon, label: 'shell.folderIcon.icons.briefcase' },
  building: { Icon: Building2Icon, label: 'shell.folderIcon.icons.building' },
  house: { Icon: HouseIcon, label: 'shell.folderIcon.icons.house' },
  people: { Icon: UsersIcon, label: 'shell.folderIcon.icons.people' },
  school: { Icon: GraduationCapIcon, label: 'shell.folderIcon.icons.school' },
  receipt: { Icon: ReceiptIcon, label: 'shell.folderIcon.icons.receipt' },
  bank: { Icon: LandmarkIcon, label: 'shell.folderIcon.icons.bank' },
  cart: { Icon: ShoppingCartIcon, label: 'shell.folderIcon.icons.cart' },
  plane: { Icon: PlaneIcon, label: 'shell.folderIcon.icons.plane' },
  car: { Icon: CarIcon, label: 'shell.folderIcon.icons.car' },
  calendar: { Icon: CalendarIcon, label: 'shell.folderIcon.icons.calendar' },
  newspaper: { Icon: NewspaperIcon, label: 'shell.folderIcon.icons.newspaper' },
  code: { Icon: CodeIcon, label: 'shell.folderIcon.icons.code' },
  key: { Icon: KeyRoundIcon, label: 'shell.folderIcon.icons.key' },
  music: { Icon: MusicIcon, label: 'shell.folderIcon.icons.music' },
  camera: { Icon: CameraIcon, label: 'shell.folderIcon.icons.camera' },
  games: { Icon: Gamepad2Icon, label: 'shell.folderIcon.icons.games' },
  idea: { Icon: LightbulbIcon, label: 'shell.folderIcon.icons.idea' },
} as const satisfies Record<string, { Icon: LucideIcon; label: string }>

export type FolderIconName = keyof typeof FOLDER_ICONS

export const FOLDER_ICON_NAMES = Object.keys(FOLDER_ICONS) as FolderIconName[]

export function isFolderIcon(name: string | undefined): name is FolderIconName {
  return name !== undefined && Object.hasOwn(FOLDER_ICONS, name)
}
