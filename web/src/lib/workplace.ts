import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import {
  type ChangedFile,
  type EditedFile,
  GetWorkplaceResponse_Sight as Sight,
  type StepPlace,
  TreeEntry_Kind as Kind,
  WorkplaceService,
} from "@rpc/letterati/v1/workplace_pb"

import { read, written } from "./bytes"
import { transport } from "./core"
import { queries } from "./models"

const api = createClient(WorkplaceService, transport)

export { Kind, Sight }

/** All that is read of where the coding agent of a room works. Paths are texts as
 * `bytes` makes them. */
const all = (room: string) => ["workplace", room]

/** Reads anew what is shown, and the rest once it is. */
export const readAgain = (room: string) => queries.invalidateQueries({ queryKey: all(room) })

/** What can be read may have changed since that was asked: a machine stops, or a
 * coding agent may not work there any more. */
const doubted = async <T>(room: string, call: Promise<T>) => {
  try {
    return await call
  } catch (error) {
    const { code } = ConnectError.from(error)
    if (code === Code.FailedPrecondition || code === Code.NotFound)
      void queries.invalidateQueries({ queryKey: [...all(room), "where"] })
    throw error
  }
}

/** It is read whenever it comes into sight, and by no other of the browser's reasons:
 * what one is reading is not to change by itself. */
const live = {
  structuralSharing: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
} as const

/** `every` is how often it is asked again, in milliseconds, where that is worth it. */
export function useWorkplace(room: string, shown: boolean, every?: number) {
  return useQuery({
    ...live,
    enabled: shown,
    refetchInterval: every,
    queryKey: [...all(room), "where"],
    queryFn: async ({ signal }) => {
      const { sight, repository, trees, recent, directory } = await api.getWorkplace(
        { roomId: room },
        { signal },
      )
      return {
        sight,
        repository,
        directory: read(directory),
        recent: read(recent),
        trees: trees.map(({ path, branch }) => ({ path: read(path), branch })),
      }
    },
  })
}

export type Change = Omit<ChangedFile, "path" | "from" | "$typeName" | "$unknown"> & {
  path: string
  from: string
}
export type { EditedFile, StepPlace }

export function useChanges(room: string, tree: string | undefined, shown: boolean) {
  return useQuery({
    ...live,
    queryKey: [...all(room), "changes", tree],
    enabled: shown && tree !== undefined,
    queryFn: async ({ signal }) => {
      const { against, files, more, edited, readAt } = await doubted(
        room,
        api.listChanges({ roomId: room, tree: written(tree!) }, { signal }),
      )
      const changes = files.map((f): Change => ({ ...f, path: read(f.path), from: read(f.from) }))
      return { against, changes, more, edited, readAt }
    },
  })
}

export function useDiff(room: string, tree: string, { path, from }: Change, shown: boolean) {
  return useQuery({
    ...live,
    queryKey: [...all(room), "diff", tree, path, from],
    enabled: shown,
    queryFn: ({ signal }) =>
      doubted(
        room,
        api.getChange(
          { roomId: room, tree: written(tree), path: written(path), from: written(from) },
          { signal },
        ),
      ),
  })
}

export function useEdits(room: string, path: string, shown: boolean) {
  return useQuery({
    ...live,
    queryKey: [...all(room), "edits", path],
    enabled: shown,
    queryFn: ({ signal }) => api.listEdits({ roomId: room, path }, { signal }),
  })
}

export function useDirectory(
  room: string,
  tree: string,
  path: string,
  ignored: boolean,
  shown: boolean,
) {
  return useQuery({
    ...live,
    queryKey: [...all(room), "files", tree, path, ignored],
    enabled: shown,
    queryFn: async ({ signal }) => {
      const { files, more } = await doubted(
        room,
        api.listFiles(
          { roomId: room, tree: written(tree), path: written(path), ignored },
          { signal },
        ),
      )
      return { files: files.map((f) => ({ ...f, name: read(f.name) })), more }
    },
  })
}

/** Files of the directory of a room, by what somebody has typed of their paths. None where the
 * machine cannot be asked. */
export const findFiles = (room: string, words: string, signal: AbortSignal) =>
  api.findFiles({ roomId: room, words }, { signal }).then(
    ({ paths }) => paths,
    () => [],
  )

/** A file, by its path in a tree or as the edits name it. */
export interface Asked {
  tree: string
  path: string
  edited?: boolean
}

export function useFile(room: string, { tree, path, edited = false }: Asked, shown: boolean) {
  return useQuery({
    ...live,
    queryKey: [...all(room), "file", edited ? "edited" : tree, path],
    enabled: shown,
    queryFn: ({ signal }) =>
      doubted(
        room,
        api.readFile(
          { roomId: room, tree: written(edited ? "" : tree), path: written(path), edited },
          { signal },
        ),
      ),
  })
}

export const isGone = (error: unknown) => ConnectError.from(error).code === Code.NotFound

/** What the machine said, where it was the machine that refused. */
export const saidWhy = (error: unknown) => {
  const { code, rawMessage } = ConnectError.from(error)
  return code === Code.InvalidArgument ? rawMessage : ""
}
